package connection

import (
	gocontext "context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/flanksource/commons/har"
	"github.com/flanksource/commons/logger"
	"github.com/flanksource/commons/properties"
	"github.com/onsi/gomega"

	"github.com/flanksource/duty/context"
	"github.com/flanksource/duty/types"
)

const (
	fakeSessionToken = "FAKE-SESSION-TOKEN-0123456789-NOT-A-REAL-CREDENTIAL"
	fakeSecretKey    = "FAKE-SECRET-KEY-0123456789-NOT-A-REAL-CREDENTIAL"
)

// captureStderr returns what fn writes to os.Stderr, which is where HTTP dumps
// go regardless of the logger's own output.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	g := gomega.NewWithT(t)
	reader, writer, err := os.Pipe()
	g.Expect(err).ToNot(gomega.HaveOccurred())

	output := make(chan string)
	go func() {
		data, _ := io.ReadAll(reader)
		output <- string(data)
	}()

	original := os.Stderr
	os.Stderr = writer
	defer func() { os.Stderr = original }()
	fn()
	g.Expect(writer.Close()).To(gomega.Succeed())
	return <-output
}

func TestAWSTraceLoggingRedactsCredentials(t *testing.T) {
	g := gomega.NewWithT(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/xml")
		_, _ = io.WriteString(w, `<AssumeRoleResponse><AssumeRoleResult><Credentials><AccessKeyId>FAKEKEYID</AccessKeyId><SecretAccessKey>`+
			fakeSecretKey+`</SecretAccessKey><SessionToken>`+fakeSessionToken+
			`</SessionToken><Expiration>2030-01-01T00:00:00Z</Expiration></Credentials></AssumeRoleResult></AssumeRoleResponse>`)
	}))
	defer server.Close()

	previous := properties.Get("log.level.aws")
	properties.Set("log.level.aws", "trace")
	t.Cleanup(func() { properties.Set("log.level.aws", previous) })

	conn := AWSConnection{
		AccessKey: types.EnvVar{ValueStatic: "FAKEKEYID"},
		SecretKey: types.EnvVar{ValueStatic: fakeSecretKey},
		Region:    "us-east-1",
	}
	output := captureStderr(t, func() {
		cfg, err := conn.Client(context.NewContext(gocontext.TODO()))
		g.Expect(err).ToNot(gomega.HaveOccurred())
		client := sts.NewFromConfig(cfg, func(o *sts.Options) {
			o.BaseEndpoint = &server.URL
			o.Credentials = credentials.NewStaticCredentialsProvider("FAKEKEYID", fakeSecretKey, fakeSessionToken)
		})
		role := "arn:aws:iam::000000000000:role/example"
		session := "example"
		result, err := client.AssumeRole(gocontext.TODO(), &sts.AssumeRoleInput{RoleArn: &role, RoleSessionName: &session})
		g.Expect(err).ToNot(gomega.HaveOccurred())
		g.Expect(*result.Credentials.SessionToken).To(gomega.Equal(fakeSessionToken))
	})

	g.Expect(output).To(gomega.ContainSubstring("Amz-Sdk-Request"), "HTTP logging must stay on")
	g.Expect(output).To(gomega.ContainSubstring("Action=AssumeRole"), "bodies must still be logged")
	g.Expect(output).ToNot(gomega.ContainSubstring(fakeSessionToken))
	g.Expect(output).ToNot(gomega.ContainSubstring(fakeSecretKey))
}

func TestHTTPLoggingOmitsKubernetesSecretBodies(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"items":[{"data":{"tls.crt":"`+fakeSecretKey+`"}}]}`)
	}))
	defer server.Close()

	for path, bodyLogged := range map[string]bool{
		"/api/v1/secrets": false,
		"/api/v1/namespaces/default/secrets/example":              false,
		"/k8s/clusters/example/api/v1/secrets":                    false,
		"/api/v1/namespaces/default/serviceaccounts/app/token":    false,
		"/apis/example.com/v1/namespaces/default/connections/one": false,
		"/api/v1/namespaces/default/configmaps":                   true,
	} {
		t.Run(path, func(t *testing.T) {
			g := gomega.NewWithT(t)
			ctx := testObservabilityContext{logHeaders: true, logBodies: true}
			output := captureStderr(t, func() {
				client := &http.Client{Transport: applyHTTPObservability(ctx, "kubernetes", http.DefaultTransport, nil)}
				resp, err := client.Post(server.URL+path, "application/json", strings.NewReader(`{"stringData":{"tls.crt":"`+fakeSecretKey+`"}}`))
				g.Expect(err).ToNot(gomega.HaveOccurred())
				_ = resp.Body.Close()
			})
			g.Expect(output).To(gomega.And(gomega.ContainSubstring(path), gomega.ContainSubstring("200 OK")))
			g.Expect(strings.Contains(output, fakeSecretKey)).To(gomega.Equal(bodyLogged))
		})
	}
}

func TestBlobDebugTransportRedactsCredentials(t *testing.T) {
	g := gomega.NewWithT(t)
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()

	output := captureStderr(t, func() {
		req, err := http.NewRequest(http.MethodGet, server.URL+"/bucket", nil)
		g.Expect(err).ToNot(gomega.HaveOccurred())
		req.Header.Set("X-Amz-Security-Token", fakeSessionToken)
		resp, err := (&http.Client{Transport: debugTransport()}).Do(req)
		g.Expect(err).ToNot(gomega.HaveOccurred())
		_ = resp.Body.Close()
	})

	g.Expect(output).To(gomega.ContainSubstring("/bucket"))
	g.Expect(output).ToNot(gomega.ContainSubstring(fakeSessionToken))
}

func TestMetadataHARRedactsPresignedURLs(t *testing.T) {
	g := gomega.NewWithT(t)
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()

	collector := har.NewCollector(har.DefaultConfig())
	ctx := testObservabilityContext{collector: collector, harLevel: logger.Debug}
	client := &http.Client{Transport: applyHTTPObservability(ctx, "aws", http.DefaultTransport, nil)}
	resp, err := client.Get(server.URL + "/object?part=2&X-Amz-Security-Token=" + fakeSessionToken + "&X-Amz-Signature=" + fakeSecretKey)
	g.Expect(err).ToNot(gomega.HaveOccurred())
	_ = resp.Body.Close()

	g.Expect(collector.Entries()).To(gomega.HaveLen(1))
	recorded, err := json.Marshal(collector.Entries())
	g.Expect(err).ToNot(gomega.HaveOccurred())
	g.Expect(string(recorded)).To(gomega.And(gomega.ContainSubstring("/object"), gomega.ContainSubstring("part")))
	g.Expect(string(recorded)).ToNot(gomega.ContainSubstring(fakeSessionToken))
	g.Expect(string(recorded)).ToNot(gomega.ContainSubstring(fakeSecretKey))
}
