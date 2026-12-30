package connection

import (
	gocontext "context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	ginkgo "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/flanksource/duty/models"
)

func TestHTTPAuth(t *testing.T) {
	RegisterFailHandler(ginkgo.Fail)
	ginkgo.RunSpecs(t, "HTTP connection auth")
}

func getStatus(conn HTTPConnection, url string) int {
	client, err := CreateHTTPClient(nil, conn)
	Expect(err).ToNot(HaveOccurred())
	response, err := client.R(gocontext.Background()).Get(url)
	Expect(err).ToNot(HaveOccurred())
	defer response.Body.Close() //nolint:errcheck
	return response.StatusCode
}

var _ = ginkgo.Describe("AWS SigV4", func() {
	var received http.Header
	var server *httptest.Server
	conn := HTTPConnection{
		AWSSigV4: &AWSSigV4{Service: "es"},
		AwsConfig: &cachedAWSConfig{aws.Config{
			Region:      "eu-west-1",
			Credentials: credentials.NewStaticCredentialsProvider("access", "secret", "session"),
		}},
	}

	ginkgo.BeforeEach(func() {
		server = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { received = r.Header.Clone() }))
		ginkgo.DeferCleanup(server.Close)
	})

	expectSigned := func() {
		Expect(received.Get("Authorization")).To(And(HavePrefix("AWS4-HMAC-SHA256 Credential=access/"), ContainSubstring("/eu-west-1/es/aws4_request")))
		Expect(received.Get("X-Amz-Security-Token")).To(Equal("session"))
	}

	ginkgo.It("signs requests from the client", func() {
		Expect(getStatus(conn, server.URL)).To(Equal(http.StatusOK))
		expectSigned()
	})

	ginkgo.It("signs requests from the transport", func() {
		transport, err := conn.Transport()
		Expect(err).ToNot(HaveOccurred())
		response, err := (&http.Client{Transport: transport}).Get(server.URL)
		Expect(err).ToNot(HaveOccurred())
		Expect(response.Body.Close()).To(Succeed())
		expectSigned()
	})
})

var _ = ginkgo.Describe("NTLM", func() {
	for _, field := range []string{"ntlm", "ntlmv2"} {
		ginkgo.Describe(field, func() {
			var conn HTTPConnection

			ginkgo.BeforeEach(func() {
				conn = HTTPConnection{}
				spec := `{"url": "http://example.com", "username": {"value": "user"}, "password": {"value": "pass"}, "` + field + `": true}`
				Expect(json.Unmarshal([]byte(spec), &conn)).To(Succeed())
			})

			rejected := MatchError(ContainSubstring("ntlm and ntlmv2 are no longer supported"))

			ginkgo.It("is rejected when hydrating", func() {
				_, err := conn.Hydrate(mockConnectionContext{Context: gocontext.Background()}, "default")
				Expect(err).To(rejected)
			})

			ginkgo.It("is rejected when the credentials come from a named connection", func() {
				ctx := mockConnectionContext{Context: gocontext.Background(), connection: &models.Connection{
					Type: models.ConnectionTypeHTTP, URL: "http://example.com", Username: "user", Password: "pass",
				}}
				named := HTTPConnection{ConnectionName: "connection://http"}
				named.NTLM, named.NTLMV2 = conn.NTLM, conn.NTLMV2
				_, err := named.Hydrate(ctx, "default")
				Expect(err).To(rejected)
			})

			ginkgo.It("is rejected by the client", func() {
				_, err := CreateHTTPClient(nil, conn)
				Expect(err).To(rejected)
			})

			ginkgo.It("is rejected by the transport", func() {
				_, err := conn.Transport()
				Expect(err).To(rejected)
			})
		})
	}
})
