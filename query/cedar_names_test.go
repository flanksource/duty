package query

import (
	"github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/samber/lo"

	"github.com/flanksource/duty/models"
	"github.com/flanksource/duty/types"
)

var _ = ginkgo.DescribeTable("CedarType", func(configType, expected string) {
	Expect(CedarType(configType)).To(Equal(expected))
},
	ginkgo.Entry("a config type that Cedar accepts", "Kubernetes::HelmRelease", "Kubernetes::HelmRelease"),
	ginkgo.Entry("three parts", "AWS::EC2::Instance", "AWS::EC2::Instance"),
	ginkgo.Entry("an empty part", "AWS::::Account", "AWS::Account"),
	ginkgo.Entry("other characters", "Azure::Microsoft.Compute/virtualMachines", "Azure::Microsoft_Compute_virtualMachines"),
	ginkgo.Entry("a leading digit", "Example::3DModel", "Example::_3DModel"),
	ginkgo.Entry("a reserved word", "Example::in", "Example::in_"),
	ginkgo.Entry("a reserved type", "Kubernetes::Action", "Kubernetes::Action_"),
	ginkgo.Entry("no provider", "Car", "Config::Car"),
	ginkgo.Entry("nothing", "", ""),
)

var _ = ginkgo.DescribeTable("CedarName", func(configType, name string, tags types.JSONStringMap, config, expected string) {
	Expect(CedarName(models.ConfigItem{Type: &configType, Name: &name, Tags: tags, Config: lo.EmptyableToPtr(config)})).To(Equal(expected))
},
	ginkgo.Entry("a namespaced object", "Kubernetes::Deployment", "web", types.JSONStringMap{"cluster": "prod", "namespace": "shop"}, "", "prod/shop/web"),
	ginkgo.Entry("a namespace", "Kubernetes::Namespace", "shop", types.JSONStringMap{"cluster": "prod", "namespace": "shop"}, "", "prod/shop"),
	ginkgo.Entry("a cluster", "Kubernetes::Cluster", "prod", types.JSONStringMap{"cluster": "prod"}, "", "prod"),
	ginkgo.Entry("a Worker", "Cloudflare::Worker", "shop", types.JSONStringMap{"account": "acme"}, "", "acme/shop"),
	ginkgo.Entry("an account", "Cloudflare::Account", "acme", types.JSONStringMap{"account": "acme"}, "", "acme"),
	ginkgo.Entry("a regional resource", "AWS::RDS::DBInstance", "orders", types.JSONStringMap{"account": "123456789012", "region": "eu-west-1"}, "", "123456789012/eu-west-1/orders"),
	ginkgo.Entry("an AWS account", "AWS::::Account", "acme-prod", types.JSONStringMap{"account": "123456789012"}, "", "acme-prod"),
	ginkgo.Entry("a repository", "GitHub::Repository", "acme/shop", types.JSONStringMap{"owner": "acme"}, `{"id": 1234567890}`, "acme/shop-123456"),
	ginkgo.Entry("a repository with a short ID", "GitHub::Repository", "acme/shop", nil, `{"id": 123}`, "acme/shop-123"),
	ginkgo.Entry("a repository without an ID has none", "GitHub::Repository", "acme/shop", nil, `{}`, ""),
	ginkgo.Entry("a type that has no location", "Car", "beetle", types.JSONStringMap{"cluster": "prod"}, "", "beetle"),
)
