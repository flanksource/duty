package connection

import (
	gocontext "context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	ginkgo "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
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
