package tests

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	ginkgo "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/samber/lo"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/gorm"

	duty "github.com/flanksource/duty"
	"github.com/flanksource/duty/context"
	"github.com/flanksource/duty/job"
	"github.com/flanksource/duty/models"
	"github.com/flanksource/duty/query"
	"github.com/flanksource/duty/rls"
	"github.com/flanksource/duty/tests/fixtures/dummy"
	"github.com/flanksource/duty/types"
)

var (
	eksClusterCatalogChange = models.CatalogChange{
		ID:            uuid.MustParse(dummy.EKSClusterCreateChange.ID),
		ConfigID:      uuid.MustParse(dummy.EKSClusterCreateChange.ConfigID),
		Name:          dummy.EKSCluster.Name,
		Type:          dummy.EKSCluster.Type,
		Tags:          dummy.EKSCluster.Tags,
		CreatedAt:     dummy.EKSClusterCreateChange.CreatedAt,
		Severity:      lo.ToPtr(string(dummy.EKSClusterCreateChange.Severity)),
		ChangeType:    dummy.EKSClusterCreateChange.ChangeType,
		Source:        &dummy.EKSClusterCreateChange.Source,
		Summary:       &dummy.EKSClusterCreateChange.Summary,
		Count:         dummy.EKSClusterCreateChange.Count,
		FirstObserved: dummy.EKSClusterCreateChange.FirstObserved,
		AgentID:       &dummy.EKSCluster.AgentID,
	}

	kubernetesNodeACatalogChange = models.CatalogChange{
		ID:            uuid.MustParse(dummy.KubernetesNodeAChange.ID),
		ConfigID:      uuid.MustParse(dummy.KubernetesNodeAChange.ConfigID),
		Name:          dummy.KubernetesNodeA.Name,
		Type:          dummy.KubernetesNodeA.Type,
		Tags:          dummy.KubernetesNodeA.Tags,
		CreatedAt:     dummy.KubernetesNodeAChange.CreatedAt,
		Severity:      lo.ToPtr(string(dummy.KubernetesNodeAChange.Severity)),
		ChangeType:    dummy.KubernetesNodeAChange.ChangeType,
		Source:        &dummy.KubernetesNodeAChange.Source,
		Summary:       &dummy.KubernetesNodeAChange.Summary,
		Count:         dummy.KubernetesNodeAChange.Count,
		FirstObserved: dummy.KubernetesNodeAChange.FirstObserved,
		AgentID:       &dummy.KubernetesNodeA.AgentID,
	}
)

var _ = ginkgo.Describe("SearchResourceSelectors", func() {
	testData := []struct {
		description   string
		query         query.SearchResourcesRequest
		Canaries      []models.Canary
		Configs       []models.ConfigItem
		Components    []models.Component
		Checks        []models.Check
		ConfigChanges []models.CatalogChange
		Playbooks     []models.Playbook
		Connections   []models.Connection
	}{
		{
			description: "id",
			query: query.SearchResourcesRequest{
				Configs:       []types.ResourceSelector{{ID: dummy.EKSCluster.ID.String()}},
				Components:    []types.ResourceSelector{{ID: dummy.Logistics.ID.String()}},
				Checks:        []types.ResourceSelector{{ID: dummy.LogisticsAPIHealthHTTPCheck.ID.String()}},
				ConfigChanges: []types.ResourceSelector{{ID: dummy.EKSClusterCreateChange.ID}},
			},
			Components:    []models.Component{dummy.Logistics},
			Checks:        []models.Check{dummy.LogisticsAPIHealthHTTPCheck},
			Configs:       []models.ConfigItem{dummy.EKSCluster},
			ConfigChanges: []models.CatalogChange{eksClusterCatalogChange},
		},
		{
			description: "health",
			query: query.SearchResourcesRequest{
				Configs:    []types.ResourceSelector{{Health: types.MatchExpression(models.HealthHealthy)}},
				Components: []types.ResourceSelector{{Health: types.MatchExpression(models.HealthHealthy)}},
				Checks:     []types.ResourceSelector{{Health: types.MatchExpression(models.HealthHealthy)}},
			},
			Components: []models.Component{dummy.Logistics},
			Checks:     []models.Check{dummy.LogisticsAPIHealthHTTPCheck, dummy.LogisticsAPIHomeHTTPCheck},
			Configs:    []models.ConfigItem{dummy.KubernetesNodeAKSPool1, dummy.KubernetesNodeA, dummy.KubernetesNodeB},
		},
		{
			description: "namespace | configs",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Namespace: "missioncontrol", Types: []string{*dummy.LogisticsDBRDS.Type}}},
			},
			Configs: []models.ConfigItem{dummy.LogisticsDBRDS},
		},
		{
			description: "name prefix | configs | By Field",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Name: "node*"}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesNodeA, dummy.KubernetesNodeB},
		},
		{
			description: "name prefix with label selector",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Search: "node*)", LabelSelector: "region=us-west-2"}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesNodeB},
		},
		{
			description: "type exact match",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Types: []string{"Kubernetes::Cluster"}}},
			},
			Configs: []models.ConfigItem{
				dummy.KubernetesCluster,
			},
		},
		{
			description: "type suffix (implicit)", // if the user searches for type=POD, we must match Kubernetes::Pod
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Types: []string{"cluster"}}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesCluster},
		},
		{
			description: "type prefix | configs",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Types: []string{"Logistics::DB*"}}},
			},
			Configs: []models.ConfigItem{dummy.LogisticsDBRDS},
		},
		{
			description: "type wildcard matching multiple types | configs",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Types: []string{"Kubernetes::*"}}},
			},
			Configs: []models.ConfigItem{
				dummy.KubernetesCluster,
				dummy.KubernetesNodeA,
				dummy.KubernetesNodeB,
				dummy.KubernetesNodeAKSPool1,
				dummy.LogisticsAPIDeployment,
				dummy.LogisticsAPIReplicaSet,
				dummy.LogisticsAPIPodConfig,
				dummy.LogisticsUIDeployment,
				dummy.LogisticsUIReplicaSet,
				dummy.LogisticsUIPodConfig,
				dummy.LogisticsWorkerDeployment,
				dummy.MissionControlNamespace,
			},
		},
		{
			description: "status prefix | configs",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Statuses: []string{"Run*"}}},
			},
			Configs: []models.ConfigItem{dummy.LogisticsAPIPodConfig},
		},
		{
			description: "health exclusion | configs",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Health: "!healthy"}},
			},
			Configs: []models.ConfigItem{dummy.EKSCluster, dummy.KubernetesCluster},
		},
		{
			description: "health inclusion | configs",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Health: "unknown"}},
			},
			Configs: []models.ConfigItem{dummy.EKSCluster, dummy.KubernetesCluster},
		},
		{
			description: "health exclusion | checks",
			query: query.SearchResourcesRequest{
				Checks: []types.ResourceSelector{{Health: "!healthy"}},
			},
			Checks: []models.Check{dummy.LogisticsDBCheck},
		},
		{
			description: "namespace | configs",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Namespace: "missioncontrol", Types: []string{*dummy.LogisticsDBRDS.Type}}},
			},
			Configs: []models.ConfigItem{dummy.LogisticsDBRDS},
		},
		{
			description: "config changes by multiple config types",
			query: query.SearchResourcesRequest{
				ConfigChanges: []types.ResourceSelector{{Types: []string{*dummy.EKSCluster.Type, *dummy.KubernetesNodeA.Type}}},
			},
			ConfigChanges: []models.CatalogChange{eksClusterCatalogChange, kubernetesNodeACatalogChange},
		},
		// TODO: Currently search does not support labels/tags
		// {
		// 	description: "tag prefix - eg #1",
		// 	Configs:     []models.ConfigItem{dummy.EKSCluster},
		// 	query: query.SearchResourcesRequest{
		// 		Configs: []types.ResourceSelector{
		// 			{
		// 				// FieldSelector: fmt.Sprintf("config_class=%s", models.ConfigClassCluster),
		// 				Search: "aws*",
		// 			},
		// 		},
		// 	},
		// },
		// {
		// 	description: "tag prefix - eg #2",
		// 	query: query.SearchResourcesRequest{
		// 		Configs: []types.ResourceSelector{{FieldSelector: fmt.Sprintf("config_class=%s", models.ConfigClassCluster), Search: "demo*"}},
		// 	},
		// 	Configs: []models.ConfigItem{dummy.KubernetesCluster},
		// },
		// {
		// 	description: "label prefix - eg #1",
		// 	query: query.SearchResourcesRequest{
		// 		Configs: []types.ResourceSelector{{FieldSelector: fmt.Sprintf("config_class=%s", models.ConfigClassCluster), Search: "prod*"}},
		// 	},
		// 	Configs: []models.ConfigItem{dummy.EKSCluster},
		// },
		// {
		// 	description: "label prefix - eg #2",
		// 	query: query.SearchResourcesRequest{
		// 		Configs: []types.ResourceSelector{{FieldSelector: fmt.Sprintf("config_class=%s", models.ConfigClassCluster), Search: "develop*"}},
		// 	},
		// 	Configs: []models.ConfigItem{dummy.KubernetesCluster},
		// },
		{
			description: "labels | Equals Query",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{LabelSelector: "telemetry=enabled,environment=production"}},
			},
			Configs: []models.ConfigItem{dummy.EKSCluster},
		},
		{
			description: "labels | Not Equals Query",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{LabelSelector: "telemetry=enabled,environment!=production"}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesCluster},
		},
		{
			description: "labels | IN Query",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{LabelSelector: "app in (frontend,backend)"}},
			},
			Configs: []models.ConfigItem{dummy.EC2InstanceA, dummy.EC2InstanceB},
		},
		{
			description: "labels | NOT IN Query",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{LabelSelector: "app notin (frontend,logistics)"}},
			},
			Configs: []models.ConfigItem{dummy.EC2InstanceA},
		},
		{
			description: "labels | Exists Query",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{LabelSelector: "telemetry,environment"}},
			},
			Configs: []models.ConfigItem{dummy.EKSCluster, dummy.KubernetesCluster},
		},
		{
			description: "labels | DoesNotExist Query",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{LabelSelector: "!storageprofile", Types: []string{"Kubernetes::Node"}}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesNodeA},
		},
		{
			description: "search | field selector | prefix | configs",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Search: "config_class=Virtual*"}},
			},
			Configs: []models.ConfigItem{dummy.EC2InstanceA, dummy.EC2InstanceB},
		},
		{
			description: "field selector | Tag selector Equals Query",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Types: []string{"EKS::Cluster"}, TagSelector: "cluster=aws,account=flanksource"}},
			},
			Configs: []models.ConfigItem{dummy.EKSCluster},
		},
		{
			description: "field selector | Tag selector Not Equals Query",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{TagSelector: "cluster!=aws", Types: []string{"Kubernetes::Cluster"}}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesCluster},
		},
		{
			description: "config changes by config type",
			query: query.SearchResourcesRequest{
				ConfigChanges: []types.ResourceSelector{{Types: []string{*dummy.EKSCluster.Type}}},
			},
			ConfigChanges: []models.CatalogChange{eksClusterCatalogChange},
		},
		{
			description: "config changes with limit",
			query: query.SearchResourcesRequest{
				Limit:         1,
				ConfigChanges: []types.ResourceSelector{{Types: []string{*dummy.EKSCluster.Type}}},
			},
			ConfigChanges: []models.CatalogChange{eksClusterCatalogChange},
		},
		{
			description: "playbook by id",
			query: query.SearchResourcesRequest{
				Playbooks: []types.ResourceSelector{{ID: dummy.EchoConfig.ID.String()}},
			},
			Playbooks: []models.Playbook{dummy.EchoConfig},
		},
		{
			description: "playbook by name and namespace",
			query: query.SearchResourcesRequest{
				Playbooks: []types.ResourceSelector{{Name: dummy.EchoConfig.Name, Namespace: dummy.EchoConfig.Namespace}},
			},
			Playbooks: []models.Playbook{dummy.EchoConfig},
		},
		{
			description: "connection by id",
			query: query.SearchResourcesRequest{
				Connections: []types.ResourceSelector{{ID: dummy.AWSConnection.ID.String()}},
			},
			Connections: []models.Connection{dummy.AWSConnection},
		},
		{
			description: "connection by name",
			query: query.SearchResourcesRequest{
				Connections: []types.ResourceSelector{{Name: dummy.PostgresConnection.Name}},
			},
			Connections: []models.Connection{dummy.PostgresConnection},
		},
		{
			description: "connection by type",
			query: query.SearchResourcesRequest{
				Connections: []types.ResourceSelector{{Types: []string{dummy.AWSConnection.Type}}},
			},
			Connections: []models.Connection{dummy.AWSConnection},
		},
		{
			description: "connection by namespace",
			query: query.SearchResourcesRequest{
				Connections: []types.ResourceSelector{{Namespace: dummy.PostgresConnection.Namespace}},
			},
			Connections: []models.Connection{dummy.PostgresConnection},
		},
		{
			description: "canary by id",
			query: query.SearchResourcesRequest{
				Canaries: []types.ResourceSelector{{ID: dummy.LogisticsAPICanary.ID.String()}},
			},
			Canaries: []models.Canary{dummy.LogisticsAPICanary},
		},
		{
			description: "canary by name",
			query: query.SearchResourcesRequest{
				Canaries: []types.ResourceSelector{{Name: dummy.LogisticsDBCanary.Name}},
			},
			Canaries: []models.Canary{dummy.LogisticsDBCanary},
		},
		{
			description: "canary by namespace",
			query: query.SearchResourcesRequest{
				Canaries: []types.ResourceSelector{{Namespace: "logistics"}},
			},
			Canaries: []models.Canary{dummy.LogisticsAPICanary, dummy.LogisticsDBCanary},
		},
		{
			description: "canary by name and namespace",
			query: query.SearchResourcesRequest{
				Canaries: []types.ResourceSelector{{Name: dummy.LogisticsAPICanary.Name, Namespace: dummy.LogisticsAPICanary.Namespace}},
			},
			Canaries: []models.Canary{dummy.LogisticsAPICanary},
		},
		{
			description: "canary by agent",
			query: query.SearchResourcesRequest{
				Canaries: []types.ResourceSelector{{Agent: dummy.GCPAgent.ID.String()}},
			},
			Canaries: []models.Canary{dummy.CartAPICanaryAgent},
		},
		{
			description: "canary with name prefix",
			query: query.SearchResourcesRequest{
				Canaries: []types.ResourceSelector{{Name: "dummy-logistics-*"}},
			},
			Canaries: []models.Canary{dummy.LogisticsAPICanary, dummy.LogisticsDBCanary},
		},
		{
			description: "multiple resource types including canaries",
			query: query.SearchResourcesRequest{
				Canaries: []types.ResourceSelector{{Namespace: "logistics"}},
				Checks:   []types.ResourceSelector{{ID: dummy.LogisticsAPIHealthHTTPCheck.ID.String()}},
				Configs:  []types.ResourceSelector{{ID: dummy.EKSCluster.ID.String()}},
			},
			Canaries: []models.Canary{dummy.LogisticsAPICanary, dummy.LogisticsDBCanary},
			Checks:   []models.Check{dummy.LogisticsAPIHealthHTTPCheck},
			Configs:  []models.ConfigItem{dummy.EKSCluster},
		},
		{
			description: "case insensitive | config by id",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{ID: strings.ToUpper(dummy.EKSCluster.ID.String())}},
			},
			Configs: []models.ConfigItem{dummy.EKSCluster},
		},
		{
			description: "case insensitive | config by name",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Name: "NODE-B"}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesNodeB},
		},
		{
			description: "case insensitive | config by type",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Types: []string{"kubernetes::node"}}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesNodeA, dummy.KubernetesNodeB, dummy.KubernetesNodeAKSPool1},
		},
		{
			description: "case insensitive | config by name and type",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Name: "NODE-B", Types: []string{"kubernetes::node"}}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesNodeB},
		},
		{
			description: "case insensitive | change by change_type",
			query: query.SearchResourcesRequest{
				ConfigChanges: []types.ResourceSelector{{Search: "change_type=create"}},
			},
			ConfigChanges: []models.CatalogChange{eksClusterCatalogChange, kubernetesNodeACatalogChange},
		},
		{
			description: "case insensitive | config by health",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Health: "HEALTHY"}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesNodeAKSPool1, dummy.KubernetesNodeA, dummy.KubernetesNodeB},
		},
	}

	ginkgo.Describe("search", ginkgo.Ordered, func() {
		ginkgo.BeforeAll(func() {
			Expect(query.SyncConfigCache(DefaultContext)).To(Succeed())
			Expect(query.PopulateAllTypesCache(DefaultContext)).To(Succeed())
		})

		for _, test := range testData {
			// if test.description != "type suffix (implicit)" {
			// 	continue
			// }

			ginkgo.It(test.description, func() {
				items, err := query.SearchResources(DefaultContext, test.query)
				Expect(err).To(BeNil())
				Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.Canaries...)), "should contain canaries")
				Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.Configs...)), "should contain configs")
				Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.Components...)), "should contain components")
				Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.Checks...)), "should contain checks")
				Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.ConfigChanges...)), "should contain config changes")
				Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.Playbooks...)), "should contain playbooks")
				Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.Connections...)), "should contain connections")
			})
		}

		ginkgo.It("populates timestamps when requested", func() {
			// Seed an analysis with explicit first/last observed so the mapping
			// (first_observed -> created_at, last_observed -> updated_at) is
			// unambiguous and not reliant on column defaults.
			firstObserved := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
			lastObserved := time.Date(2025, 6, 7, 8, 9, 10, 0, time.UTC)
			analysis := models.ConfigAnalysis{
				ID:            uuid.New(),
				ConfigID:      dummy.EKSCluster.ID,
				Analyzer:      "timestamp-mapping",
				AnalysisType:  models.AnalysisTypeSecurity,
				Severity:      models.SeverityLow,
				Status:        models.AnalysisStatusOpen,
				FirstObserved: &firstObserved,
				LastObserved:  &lastObserved,
			}
			Expect(DefaultContext.DB().Create(&analysis).Error).To(Succeed())
			ginkgo.DeferCleanup(func() {
				Expect(DefaultContext.DB().Where("id = ?", analysis.ID).Delete(&models.ConfigAnalysis{}).Error).To(Succeed())
			})

			items, err := query.SearchResources(DefaultContext, query.SearchResourcesRequest{
				Timestamps:     true,
				Configs:        []types.ResourceSelector{{ID: dummy.KubernetesNodeA.ID.String()}},
				ConfigAnalysis: []types.ResourceSelector{{ID: analysis.ID.String()}},
			})
			Expect(err).To(BeNil())
			Expect(items.Configs).To(HaveLen(1))
			Expect(items.Configs[0].ID).To(Equal(dummy.KubernetesNodeA.ID.String()))
			Expect(items.Configs[0].CreatedAt).ToNot(BeNil())
			Expect(items.Configs[0].CreatedAt.UTC()).To(Equal(dummy.KubernetesNodeA.CreatedAt.UTC()))
			// DeletedAt is nil for a live resource, so omitempty keeps it out.
			Expect(items.Configs[0].DeletedAt).To(BeNil())

			payload, err := json.Marshal(items.Configs[0])
			Expect(err).To(BeNil())
			Expect(string(payload)).To(ContainSubstring("created_at"))
			Expect(string(payload)).ToNot(ContainSubstring("deleted_at"))

			// config analysis maps first_observed -> created_at and last_observed -> updated_at.
			Expect(items.ConfigAnalysis).To(HaveLen(1))
			Expect(items.ConfigAnalysis[0].ID).To(Equal(analysis.ID.String()))
			Expect(items.ConfigAnalysis[0].CreatedAt).ToNot(BeNil())
			Expect(items.ConfigAnalysis[0].CreatedAt.UTC()).To(Equal(firstObserved))
			Expect(items.ConfigAnalysis[0].UpdatedAt).ToNot(BeNil())
			Expect(items.ConfigAnalysis[0].UpdatedAt.UTC()).To(Equal(lastObserved))

			analysisPayload, err := json.Marshal(items.ConfigAnalysis[0])
			Expect(err).To(BeNil())
			Expect(string(analysisPayload)).To(ContainSubstring("created_at"))
			Expect(string(analysisPayload)).To(ContainSubstring("updated_at"))
		})

		// Mission Control serves /resources/search under row-level security, as postgrest_api, which can't read the
		// connections table (#2114).
		ginkgo.It("searches as postgrest_api", func() {
			err := DefaultContext.Transaction(func(ctx context.Context, _ trace.Span) error {
				payload := rls.Payload{Config: rls.AllRows()}
				Expect(payload.SetPostgresSessionRLS(ctx.DB())).To(Succeed())
				ctx = ctx.WithRLSPayload(&payload)

				items, err := query.SearchResources(ctx, query.SearchResourcesRequest{
					Configs: []types.ResourceSelector{{ID: dummy.EKSCluster.ID.String()}},
				})
				Expect(err).To(BeNil())
				Expect(items.GetIDs()).To(ConsistOf(dummy.EKSCluster.ID.String()))

				items, err = query.SearchResources(ctx, query.SearchResourcesRequest{
					Connections: []types.ResourceSelector{{Name: dummy.PostgresConnection.Name}},
				})
				Expect(err).To(BeNil())
				Expect(items.GetIDs()).To(ConsistOf(dummy.PostgresConnection.ID.String()))
				return nil
			})
			Expect(err).To(BeNil())
		})

		ginkgo.It("omits timestamps by default", func() {
			items, err := query.SearchResources(DefaultContext, query.SearchResourcesRequest{
				Configs:        []types.ResourceSelector{{ID: dummy.KubernetesNodeA.ID.String()}},
				ConfigAnalysis: []types.ResourceSelector{{ID: dummy.LogisticsDBRDSAnalysis.ID.String()}},
			})
			Expect(err).To(BeNil())
			Expect(items.Configs).To(HaveLen(1))
			Expect(items.Configs[0].CreatedAt).To(BeNil())
			Expect(items.ConfigAnalysis).To(HaveLen(1))
			Expect(items.ConfigAnalysis[0].CreatedAt).To(BeNil())

			payload, err := json.Marshal(items.Configs[0])
			Expect(err).To(BeNil())
			Expect(string(payload)).ToNot(ContainSubstring("created_at"))
		})
	})
})

var _ = ginkgo.Describe("Config external ID resource selectors", ginkgo.Ordered, func() {
	var (
		alias            string
		deletedAlias     string
		dynamicField     string
		primaryType      string
		secondaryType    string
		wrongAgentType   string
		wrongScopeType   string
		primary          models.ConfigItem
		secondary        models.ConfigItem
		propertyOnly     models.ConfigItem
		deleted          models.ConfigItem
		dynamicProperty  models.ConfigItem
		wrongAgent       models.ConfigItem
		wrongScope       models.ConfigItem
		insertedConfigID []uuid.UUID
	)

	ginkgo.BeforeAll(func() {
		suffix := strings.ToLower(uuid.NewString())
		alias = "resource-selector-" + suffix
		deletedAlias = "resource-selector-deleted-" + suffix
		dynamicField = "selector_probe_" + strings.ReplaceAll(suffix, "-", "_")
		primaryType = "ResourceSelectorPrimary" + suffix
		secondaryType = "ResourceSelectorSecondary" + suffix
		wrongAgentType = "ResourceSelectorAgent" + suffix
		wrongScopeType = "ResourceSelectorScope" + suffix

		newConfig := func(configType, name string) models.ConfigItem {
			return models.ConfigItem{
				ID:          uuid.New(),
				AgentID:     uuid.Nil,
				ScraperID:   lo.ToPtr(dummy.KubeScrapeConfig.ID.String()),
				ConfigClass: "ResourceSelectorTest",
				Type:        lo.ToPtr(configType),
				Name:        lo.ToPtr(name),
				ExternalID:  pq.StringArray{alias},
				Labels:      lo.ToPtr(types.JSONStringMap{"selector-test": "primary"}),
			}
		}

		primary = newConfig(primaryType, "external-id-primary")
		secondary = newConfig(secondaryType, "external-id-secondary")
		propertyOnly = newConfig(primaryType, "external-id-property-only")
		propertyOnly.ExternalID = pq.StringArray{"different-" + suffix}
		propertyOnly.Properties = &types.Properties{{Name: "external_id", Text: alias}}

		deleted = newConfig(primaryType, "external-id-deleted")
		deleted.ExternalID = pq.StringArray{deletedAlias}
		deleted.DeletedAt = lo.ToPtr(time.Now())

		dynamicProperty = newConfig(primaryType, "dynamic-property")
		dynamicProperty.ExternalID = pq.StringArray{"dynamic-" + suffix}
		dynamicProperty.Properties = &types.Properties{{Name: dynamicField, Text: "works"}}

		wrongAgent = newConfig(wrongAgentType, "external-id-wrong-agent")
		wrongAgent.AgentID = dummy.HomelabAgent.ID
		wrongScope = newConfig(wrongScopeType, "external-id-wrong-scope")
		wrongScope.ScraperID = lo.ToPtr(dummy.HomelabKubeScraper.ID.String())

		configs := []models.ConfigItem{primary, secondary, propertyOnly, deleted, dynamicProperty, wrongAgent, wrongScope}
		Expect(DefaultContext.DB().Create(&configs).Error).To(Succeed())
		insertedConfigID = lo.Map(configs, func(item models.ConfigItem, _ int) uuid.UUID { return item.ID })
	})

	ginkgo.AfterAll(func() {
		Expect(DefaultContext.DB().Exec("DELETE FROM config_items WHERE id IN ?", insertedConfigID).Error).To(Succeed())
	})

	find := func(selector types.ResourceSelector) ([]uuid.UUID, error) {
		selector.Cache = "no-store"
		return query.FindConfigIDsByResourceSelector(DefaultContext, 0, selector)
	}

	ginkgo.It("trims and matches an external ID array member", func() {
		ids, err := find(types.ResourceSelector{
			Types:         []string{primaryType},
			FieldSelector: fmt.Sprintf("external_id=  %s  ", alias),
		})
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(ConsistOf([]uuid.UUID{primary.ID}))
	})

	ginkgo.It("uses the requested type to disambiguate aliases", func() {
		ids, err := find(types.ResourceSelector{Types: []string{secondaryType}, FieldSelector: "external_id=" + alias})
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(ConsistOf([]uuid.UUID{secondary.ID}))

		ids, err = find(types.ResourceSelector{Types: []string{"ResourceSelectorMissing" + alias}, FieldSelector: "external_id=" + alias})
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(BeEmpty())
	})

	ginkgo.It("does not treat an external_id property as the typed column", func() {
		ids, err := find(types.ResourceSelector{Types: []string{primaryType}, FieldSelector: "external_id=" + alias})
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(ConsistOf([]uuid.UUID{primary.ID}))
		Expect(ids).ToNot(ContainElement(propertyOnly.ID))
	})

	ginkgo.It("excludes deleted external ID matches", func() {
		ids, err := find(types.ResourceSelector{Types: []string{primaryType}, FieldSelector: "external_id=" + deletedAlias})
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(BeEmpty())
	})

	ginkgo.It("intersects the external ID with agent and scope constraints", func() {
		ids, err := find(types.ResourceSelector{
			Types:         []string{primaryType, secondaryType, wrongAgentType, wrongScopeType},
			Scope:         dummy.KubeScrapeConfig.ID.String(),
			FieldSelector: "external_id=" + alias,
		})
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(ConsistOf([]uuid.UUID{primary.ID, secondary.ID}))
		Expect(ids).ToNot(ContainElements(wrongAgent.ID, wrongScope.ID))
	})

	ginkgo.It("intersects the external ID with name and label constraints", func() {
		ids, err := find(types.ResourceSelector{
			Types:         []string{primaryType},
			Name:          "external-id-primary",
			LabelSelector: "selector-test=primary",
			FieldSelector: "external_id=" + alias,
		})
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(ConsistOf([]uuid.UUID{primary.ID}))

		ids, err = find(types.ResourceSelector{
			Types:         []string{primaryType},
			Name:          "external-id-secondary",
			LabelSelector: "selector-test=primary",
			FieldSelector: "external_id=" + alias,
		})
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(BeEmpty())
	})

	ginkgo.It("rejects a whitespace-only external ID", func() {
		ids, err := find(types.ResourceSelector{Types: []string{primaryType}, FieldSelector: "external_id=   "})
		Expect(err).To(MatchError(ContainSubstring("external_id cannot be empty")))
		Expect(ids).To(BeEmpty())
	})

	ginkgo.It("continues to resolve unknown fields as dynamic properties", func() {
		ids, err := find(types.ResourceSelector{Types: []string{primaryType}, FieldSelector: dynamicField + "=works"})
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(ConsistOf([]uuid.UUID{dynamicProperty.ID}))
	})

	ginkgo.It("applies the array predicate to config summary queries", func() {
		ids, err := query.FindConfigItemSummaryIDsByResourceSelector(DefaultContext, 0, types.ResourceSelector{
			Cache:         "no-store",
			Types:         []string{primaryType},
			FieldSelector: "external_id=" + alias,
		})
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(ConsistOf([]uuid.UUID{primary.ID}))
	})

	ginkgo.It("uses one SQL query with all selector predicates", func() {
		selector := types.ResourceSelector{
			Types:         []string{primaryType},
			Name:          primary.GetName(),
			Scope:         dummy.KubeScrapeConfig.ID.String(),
			LabelSelector: "selector-test=primary",
			FieldSelector: "external_id=" + alias,
		}
		db := DefaultContext.DB().Session(&gorm.Session{DryRun: true}).Table("config_items").Select("id")
		db, err := query.SetResourceSelectorClause(DefaultContext, selector, db, "config_items")
		Expect(err).ToNot(HaveOccurred())
		sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB { return tx.Find(&[]uuid.UUID{}) })

		Expect(strings.Count(sql, "SELECT ")).To(Equal(1), sql)
		Expect(sql).ToNot(ContainSubstring("id IN"))
		Expect(sql).To(ContainSubstring("external_id"))
		Expect(sql).To(ContainSubstring("@>"))
		Expect(sql).To(ContainSubstring("::text[]"))
		Expect(sql).To(ContainSubstring(alias))
		Expect(sql).To(ContainSubstring("scraper_id"))
		Expect(sql).To(ContainSubstring("agent_id"))
		Expect(sql).To(ContainSubstring("deleted_at IS NULL"))
		Expect(sql).To(ContainSubstring("labels"))
		Expect(sql).To(ContainSubstring("name"))
		Expect(sql).To(ContainSubstring("type"))
	})

	ginkgo.It("keeps component external IDs scalar", func() {
		selector := types.ResourceSelector{Agent: "all", FieldSelector: "external_id=Component-Alias"}
		db := DefaultContext.DB().Session(&gorm.Session{DryRun: true}).Table("components").Select("id")
		db, err := query.SetResourceSelectorClause(DefaultContext, selector, db, "components")
		Expect(err).ToNot(HaveOccurred())
		sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB { return tx.Find(&[]uuid.UUID{}) })

		Expect(sql).To(ContainSubstring("external_id"))
		Expect(sql).To(ContainSubstring("component-alias"))
		Expect(sql).ToNot(ContainSubstring("@>"))
		Expect(sql).ToNot(ContainSubstring("::text[]"))
	})

	ginkgo.It("requires a type for config relationship external-ID lookups", func() {
		_, err := duty.LookupConfigs(DefaultContext, duty.RelationshipSelectorTemplate{
			ExternalID: duty.Lookup{Value: alias},
		}, nil, nil)
		Expect(err).To(MatchError(ContainSubstring("requires a type")))

		ids, err := duty.LookupConfigs(DefaultContext, duty.RelationshipSelectorTemplate{
			ExternalID: duty.Lookup{Value: alias},
			Type:       duty.Lookup{Value: primaryType},
		}, nil, nil)
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(ConsistOf([]uuid.UUID{primary.ID}))
	})
})

var _ = ginkgo.Describe("Dynamic property field-selector comparisons", func() {
	ginkgo.DescribeTable("preserves numeric comparison operators",
		func(selector string, expected, excluded uuid.UUID) {
			ids, err := query.FindConfigIDsByResourceSelector(DefaultContext, 0, types.ResourceSelector{
				Cache:         "no-store",
				Types:         []string{"Kubernetes::Node"},
				FieldSelector: selector,
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(ids).To(ContainElement(expected))
			Expect(ids).ToNot(ContainElement(excluded))
		},
		ginkgo.Entry("greater than", "memory>50", dummy.KubernetesNodeA.ID, dummy.KubernetesNodeB.ID),
		ginkgo.Entry("less than", "memory<50", dummy.KubernetesNodeB.ID, dummy.KubernetesNodeA.ID),
	)
})

var _ = ginkgo.Describe("Search Properties", ginkgo.Ordered, ginkgo.Pending, func() {
	ginkgo.BeforeAll(func() {
		Expect(query.SyncConfigCache(DefaultContext)).To(Succeed())
		Expect(query.PopulateAllTypesCache(DefaultContext)).To(Succeed())
	})

	testData := []struct {
		description   string
		query         query.SearchResourcesRequest
		Canaries      []models.Canary
		Configs       []models.ConfigItem
		Components    []models.Component
		Checks        []models.Check
		ConfigChanges []models.CatalogChange
		Playbooks     []models.Playbook
		Connections   []models.Connection
	}{
		{
			description: "field selector | Property lookup | configs",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{Search: "properties.os=linux"}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesNodeB},
		},
		{
			description: "field selector | Property lookup Not Equals Query",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{FieldSelector: "region!=us-east-1", TagSelector: "cluster=aws"}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesNodeB},
		},
		{
			description: "field selector | Property lookup Greater Than Query",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{FieldSelector: "memory>5"}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesNodeA, dummy.KubernetesNodeB},
		},
		{
			description: "field selector | Property lookup Less Than Query",
			query: query.SearchResourcesRequest{
				Configs: []types.ResourceSelector{{FieldSelector: "memory<50"}},
			},
			Configs: []models.ConfigItem{dummy.KubernetesNodeB},
		},
	}

	for _, test := range testData {
		if test.description != "field selector | Property lookup | configs" {
			continue
		}

		ginkgo.It(test.description, func() {
			items, err := query.SearchResources(DefaultContext, test.query)
			Expect(err).To(BeNil())
			Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.Canaries...)), "should contain canaries")
			Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.Configs...)), "should contain configs")
			Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.Components...)), "should contain components")
			Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.Checks...)), "should contain checks")
			Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.ConfigChanges...)), "should contain config changes")
			Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.Playbooks...)), "should contain playbooks")
			Expect(items.GetIDs()).To(ContainElements(models.GetIDs(test.Connections...)), "should contain connections")
		})
	}
})

var _ = ginkgo.Describe("Resoure Selector limits", ginkgo.Ordered, func() {
	ginkgo.BeforeAll(func() {
		_ = query.SyncConfigCache(DefaultContext)
	})

	ginkgo.Context("It should return the fixed page size for configs", func() {
		for limit := 1; limit < 3; limit++ {
			ginkgo.It(fmt.Sprintf("should work with %d page size", limit), func() {
				items, err := query.SearchResources(DefaultContext, query.SearchResourcesRequest{
					Limit:   limit,
					Configs: []types.ResourceSelector{{Search: fmt.Sprintf("config_class=%s", models.ConfigClassNode)}},
				})

				Expect(err).To(BeNil())
				Expect(limit).To(Equal(len(items.Configs)))
			})
		}
	})

	ginkgo.Context("It should return the fixed page size for components", func() {
		for limit := 1; limit < 5; limit++ {
			ginkgo.It(fmt.Sprintf("should work with %d page size", limit), func() {
				items, err := query.SearchResources(DefaultContext, query.SearchResourcesRequest{
					Limit:      limit,
					Components: []types.ResourceSelector{{Types: []string{"Application"}}},
				})

				Expect(err).To(BeNil())
				Expect(limit).To(Equal(len(items.Components)))
			})
		}
	})

	ginkgo.Context("It should return the fixed page size for checks", func() {
		for limit := 1; limit < 3; limit++ {
			ginkgo.It(fmt.Sprintf("should work with %d page size", limit), func() {
				items, err := query.SearchResources(DefaultContext, query.SearchResourcesRequest{
					Limit:  limit,
					Checks: []types.ResourceSelector{{Types: []string{"http"}, Agent: "all"}},
				})

				Expect(err).To(BeNil())
				Expect(limit).To(Equal(len(items.Checks)))
			})
		}
	})

	ginkgo.Context("It should return the fixed page size for canaries", func() {
		for limit := 1; limit < 3; limit++ {
			ginkgo.It(fmt.Sprintf("should work with %d page size", limit), func() {
				items, err := query.SearchResources(DefaultContext, query.SearchResourcesRequest{
					Limit:    limit,
					Canaries: []types.ResourceSelector{{Namespace: "logistics"}},
				})

				Expect(err).To(BeNil())
				Expect(limit).To(Equal(len(items.Canaries)))
			})
		}
	})

	ginkgo.Context("It should return the fixed page size for all types", func() {
		for pageSize := 1; pageSize < 3; pageSize++ {
			ginkgo.It(fmt.Sprintf("should work with %d page size", pageSize), func() {
				items, err := query.SearchResources(DefaultContext, query.SearchResourcesRequest{
					Limit:      pageSize,
					Canaries:   []types.ResourceSelector{{Namespace: "logistics"}},
					Configs:    []types.ResourceSelector{{Search: fmt.Sprintf("config_class=%s", models.ConfigClassNode)}},
					Components: []types.ResourceSelector{{Types: []string{"Application"}}},
					Checks:     []types.ResourceSelector{{Types: []string{"http"}, Agent: "all"}},
				})

				Expect(err).To(BeNil())
				Expect(pageSize).To(Equal(len(items.Canaries)))
				Expect(pageSize).To(Equal(len(items.Configs)))
				Expect(pageSize).To(Equal(len(items.Components)))
				Expect(pageSize).To(Equal(len(items.Checks)))
			})
		}
	})
})

var _ = ginkgo.Describe("ResoureSelectorPEG | Sort And Group By", ginkgo.Ordered, func() {
	ginkgo.BeforeAll(func() {
		_ = query.SyncConfigCache(DefaultContext)
	})

	testData := []struct {
		description string
		query       string
		expectedIDs []uuid.UUID
		resource    string
		err         bool
		errMsg      string
	}{
		{
			description: "helm release sort by name",
			query:       `type=Helm::Release @order=-name`,
			expectedIDs: []uuid.UUID{dummy.NginxHelmRelease.ID, dummy.RedisHelmRelease.ID},
			resource:    "config",
		},
		{
			description: "helm release sort by name descending",
			query:       `type=Helm::Release @order=-name`,
			expectedIDs: []uuid.UUID{dummy.RedisHelmRelease.ID, dummy.NginxHelmRelease.ID},
			resource:    "config",
		},
	}

	fmap := map[string]func(context.Context, int, ...types.ResourceSelector) ([]uuid.UUID, error){
		"config":         query.FindConfigIDsByResourceSelector,
		"component":      query.FindComponentIDs,
		"checks":         query.FindCheckIDs,
		"config_changes": query.FindConfigChangeIDsByResourceSelector,
	}

	uuidSliceToString := func(uuids []uuid.UUID) []string {
		return lo.Map(uuids, func(item uuid.UUID, _ int) string { return item.String() })
	}

	ginkgo.Describe("peg search", func() {
		for _, tt := range testData {

			ginkgo.It(tt.description, func() {
				f, ok := fmap[tt.resource]
				Expect(ok).To(BeTrue())
				ids, err := f(DefaultContext, -1, types.ResourceSelector{Search: tt.query})

				if tt.err {
					Expect(err).ToNot(BeNil())
					Expect(err.Error()).To(ContainSubstring(tt.errMsg))
				} else {
					Expect(err).To(BeNil())
					// We convert to strings slice for readable output
					Expect(uuidSliceToString(ids)).To(ConsistOf(uuidSliceToString(tt.expectedIDs)))
				}
			})
		}
	})
})

var _ = ginkgo.Describe("View Resource Selector", func() {
	testData := []struct {
		description       string
		resourceSelectors []types.ResourceSelector
		expectedViews     []models.View
	}{
		{
			description:       "name",
			resourceSelectors: []types.ResourceSelector{{Name: "metrics"}},
			expectedViews:     []models.View{dummy.ImportedDummyViews["mc/metrics"]},
		},
		{
			description:       "namespace + name",
			resourceSelectors: []types.ResourceSelector{{Namespace: dummy.ViewDev.Namespace, Name: dummy.ViewDev.Name}},
			expectedViews:     []models.View{dummy.ViewDev},
		},
		{
			description:       "label selector - single label",
			resourceSelectors: []types.ResourceSelector{{LabelSelector: "environment=production"}},
			expectedViews:     []models.View{dummy.PodView},
		},
		{
			description:       "label selector - multiple labels",
			resourceSelectors: []types.ResourceSelector{{LabelSelector: "team=platform,environment=development"}},
			expectedViews:     []models.View{dummy.ViewDev},
		},
		{
			description:       "namespace with multiple views",
			resourceSelectors: []types.ResourceSelector{{Namespace: "default"}},
			expectedViews:     []models.View{dummy.PodView},
		},
	}

	ginkgo.Describe("FindViewsByResourceSelector", func() {
		for _, test := range testData {
			ginkgo.It(test.description, func() {
				views, err := query.FindViewsByResourceSelector(DefaultContext, -1, test.resourceSelectors...)
				Expect(err).To(BeNil())
				Expect(views).To(HaveLen(len(test.expectedViews)))
				if len(test.expectedViews) > 0 {
					Expect(models.GetIDs(views...)).To(ContainElements(models.GetIDs(test.expectedViews...)))
				}
			})
		}
	})
})

var _ = ginkgo.Describe("Config Analysis Resource Selector", func() {
	// Other suites insert additional config_analysis rows that are never cleaned
	// up, so the severity/status/type cases are scoped by config_id to stay
	// deterministic.
	logisticsConfigID := dummy.LogisticsDBRDSAnalysis.ConfigID.String()
	ec2ConfigID := dummy.EC2InstanceBAnalysis.ConfigID.String()

	testData := []struct {
		description      string
		resourceSelector types.ResourceSelector
		expectedIDs      []uuid.UUID
	}{
		{
			description:      "by config_id",
			resourceSelector: types.ResourceSelector{Search: "config_id=" + logisticsConfigID},
			expectedIDs:      []uuid.UUID{dummy.LogisticsDBRDSAnalysis.ID},
		},
		{
			description:      "config is not a config_id alias",
			resourceSelector: types.ResourceSelector{Search: "config=" + logisticsConfigID},
			expectedIDs:      nil,
		},
		{
			description:      "by analyzer",
			resourceSelector: types.ResourceSelector{Search: "analyzer=ec2-ssh-key-not-rotated"},
			expectedIDs:      []uuid.UUID{dummy.EC2InstanceBAnalysis.ID},
		},
		{
			description:      "by analyzer prefix",
			resourceSelector: types.ResourceSelector{Search: "analyzer=rds*"},
			expectedIDs:      []uuid.UUID{dummy.LogisticsDBRDSAnalysis.ID},
		},
		{
			description:      "by analysis_type",
			resourceSelector: types.ResourceSelector{Search: "analysis_type=security config_id=" + ec2ConfigID},
			expectedIDs:      []uuid.UUID{dummy.EC2InstanceBAnalysis.ID},
		},
		{
			description:      "by config type",
			resourceSelector: types.ResourceSelector{Search: "type=" + *dummy.LogisticsDBRDS.Type + " config_id=" + logisticsConfigID},
			expectedIDs:      []uuid.UUID{dummy.LogisticsDBRDSAnalysis.ID},
		},
		{
			description:      "by severity",
			resourceSelector: types.ResourceSelector{Search: "severity=critical config_id=" + logisticsConfigID},
			expectedIDs:      []uuid.UUID{dummy.LogisticsDBRDSAnalysis.ID},
		},
		{
			description:      "by status",
			resourceSelector: types.ResourceSelector{Search: "status=open config_id=" + ec2ConfigID},
			expectedIDs:      []uuid.UUID{dummy.EC2InstanceBAnalysis.ID},
		},
		{
			// Agent is folded into the search PEG as agent="all"; without the
			// agent->agent_id alias on the query model this errored at runtime.
			description:      "agent=all is a no-op filter",
			resourceSelector: types.ResourceSelector{Agent: "all", Search: "config_id=" + logisticsConfigID},
			expectedIDs:      []uuid.UUID{dummy.LogisticsDBRDSAnalysis.ID},
		},
		{
			description:      "no match for unknown analyzer",
			resourceSelector: types.ResourceSelector{Search: "analyzer=does-not-exist"},
			expectedIDs:      nil,
		},
	}

	for _, test := range testData {
		ginkgo.It(test.description, func() {
			analyses, err := query.FindConfigAnalysisByResourceSelector(DefaultContext, -1, test.resourceSelector)
			Expect(err).To(BeNil())
			gotIDs := lo.Map(analyses, func(a models.ConfigAnalysis, _ int) uuid.UUID { return a.ID })
			Expect(gotIDs).To(ConsistOf(test.expectedIDs))
		})
	}

	ginkgo.It("finds high or critical pod analysis", func() {
		analyses, err := query.FindConfigAnalysisByResourceSelector(DefaultContext, -1, types.ResourceSelector{Search: "severity=high,critical type=Kubernetes::Pod"})
		Expect(err).To(BeNil())
		gotIDs := lo.Map(analyses, func(a models.ConfigAnalysis, _ int) uuid.UUID { return a.ID })
		Expect(gotIDs).To(ContainElement(dummy.LogisticsAPIPodAnalysis.ID))
	})

	ginkgo.It("does not expose analysis json search", func() {
		_, err := query.FindConfigAnalysisByResourceSelector(DefaultContext, -1, types.ResourceSelector{Search: "analysis.foo=bar"})
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("query for column:analysis.foo"))
	})

	ginkgo.It("flows through SearchResources", func() {
		response, err := query.SearchResources(DefaultContext, query.SearchResourcesRequest{
			ConfigAnalysis: []types.ResourceSelector{{Search: "analyzer=rds-port-exposed"}},
		})
		Expect(err).To(BeNil())
		Expect(response.ConfigAnalysis).To(HaveLen(1))
		Expect(response.ConfigAnalysis[0].ID).To(Equal(dummy.LogisticsDBRDSAnalysis.ID.String()))
		Expect(response.ConfigAnalysis[0].Name).To(Equal("rds-port-exposed"))
		Expect(response.ConfigAnalysis[0].Type).To(Equal(string(models.AnalysisTypeSecurity)))
		Expect(response.ConfigAnalysis[0].Severity).To(Equal(lo.ToPtr(string(models.SeverityCritical))))
	})
})

// A transaction has one connection, which can only run one query at a time.
var _ = ginkgo.Describe("SearchResources in a row-level security transaction", func() {
	search := func(request query.SearchResourcesRequest) *query.SearchResourcesResponse {
		ginkgo.GinkgoHelper()
		var response *query.SearchResourcesResponse
		err := DefaultContext.Transaction(func(ctx context.Context, _ trace.Span) error {
			payload := &rls.Payload{Config: rls.AllRows(), Playbook: rls.AllRows()}
			if err := payload.SetPostgresSessionRLS(ctx.DB()); err != nil {
				return err
			}
			var err error
			response, err = query.SearchResources(ctx.WithRLSPayload(payload), request)
			return err
		})
		Expect(err).ToNot(HaveOccurred())
		return response
	}

	insights := []types.ResourceSelector{{Search: "analyzer=rds-port-exposed"}}

	ginkgo.It("searches one type", func() {
		for range 50 {
			Expect(search(query.SearchResourcesRequest{ConfigAnalysis: insights}).ConfigAnalysis).To(HaveLen(1))
		}
	})

	ginkgo.It("searches several types", func() {
		for range 50 {
			response := search(query.SearchResourcesRequest{
				ConfigAnalysis: insights,
				Configs:        []types.ResourceSelector{{ID: dummy.EKSCluster.ID.String()}},
				Playbooks:      []types.ResourceSelector{{ID: dummy.EchoConfig.ID.String()}},
			})
			Expect(response.ConfigAnalysis).To(HaveLen(1))
			Expect(response.Configs).To(HaveLen(1))
			Expect(response.Playbooks).To(HaveLen(1))
		}
	})
})

var _ = ginkgo.Describe("Resoure Selector with PEG", ginkgo.Ordered, func() {
	ginkgo.BeforeAll(func() {
		_ = query.SyncConfigCache(DefaultContext)

		// Refresh materialized view for config_summary
		_ = job.RefreshConfigItemSummary7d(DefaultContext)
	})

	// = , != , item in list, item not in list, prefix, suffix, date operations (created_at, updated_at), agent query
	testData := []struct {
		description string
		query       string
		expectedIDs []uuid.UUID
		resource    string
		err         bool
		errMsg      string
	}{
		{
			description: "config item direct query without quotes",
			query:       `node-b`,
			expectedIDs: []uuid.UUID{dummy.KubernetesNodeB.ID},
			resource:    "config",
		},
		{
			description: "config item direct query with quotes",
			query:       `"node-b"`,
			expectedIDs: []uuid.UUID{dummy.KubernetesNodeB.ID},
			resource:    "config",
		},
		{
			description: "config item direct query case-insensitive",
			query:       `NODE-B`,
			expectedIDs: []uuid.UUID{dummy.KubernetesNodeB.ID},
			resource:    "config",
		},
		{
			description: "config item direct query no match",
			query:       `unknown-name-config`,
			expectedIDs: []uuid.UUID{},
			resource:    "config",
		},
		{
			description: "config selectors deliberately reject cost predicates",
			query:       `cost_total_30d>0`,
			resource:    "config",
			err:         true,
			errMsg:      "query for column:cost_total_30d",
		},
		{
			description: "config item name query no match",
			query:       `name=unknown-name-config`,
			expectedIDs: []uuid.UUID{},
			resource:    "config",
		},
		{
			description: "config item query with :: in string",
			query:       `name=node-b type=Kubernetes::Node`,
			expectedIDs: []uuid.UUID{dummy.KubernetesNodeB.ID},
			resource:    "config",
		},
		{
			description: "config item query case-insensitive",
			query:       `name=NODE-B type=kubernetes::node`,
			expectedIDs: []uuid.UUID{dummy.KubernetesNodeB.ID},
			resource:    "config",
		},
		{
			description: "config item query with quotes",
			query:       `name="node-b" type="Kubernetes::Node"`,
			expectedIDs: []uuid.UUID{dummy.KubernetesNodeB.ID},
			resource:    "config",
		},
		{
			description: "config item not equal to query",
			query:       `name!="node-b" type="Kubernetes::Node"`,
			expectedIDs: []uuid.UUID{dummy.KubernetesNodeA.ID, dummy.KubernetesNodeAKSPool1.ID},
			resource:    "config",
		},
		{
			description: "component query",
			query:       `type=Application`,
			expectedIDs: []uuid.UUID{dummy.LogisticsAPI.ID, dummy.LogisticsUI.ID, dummy.LogisticsWorker.ID, dummy.KustomizeFluxComponent.ID},
			resource:    "component",
		},
		{
			description: "component in query",
			query:       `type=Application,Gap`,
			expectedIDs: []uuid.UUID{dummy.LogisticsAPI.ID, dummy.LogisticsUI.ID, dummy.LogisticsWorker.ID, dummy.KustomizeFluxComponent.ID},
			resource:    "component",
		},
		{
			description: "component agent query",
			query:       `agent="GCP"`,
			expectedIDs: []uuid.UUID{dummy.PaymentsAPI.ID},
			resource:    "component",
		},
		{
			description: "component agent_id query",
			query:       fmt.Sprintf(`agent_id="%s"`, dummy.GCPAgent.ID.String()),
			expectedIDs: []uuid.UUID{dummy.PaymentsAPI.ID},
			resource:    "component",
		},
		{
			description: "component created_at query",
			query:       `created_at>2023-01-01`,
			expectedIDs: []uuid.UUID{dummy.FluxComponent.ID},
			resource:    "component",
		},
		{
			description: "component created_at query with quotes",
			query:       `created_at>"2023-01-01"`,
			expectedIDs: []uuid.UUID{dummy.FluxComponent.ID},
			resource:    "component",
		},
		{
			// This tests now-t feature of date time
			// If this test fails, adjust relative time in query
			// for the expected result
			description: "component created_at now query",
			query:       `created_at>now-1y`,
			expectedIDs: []uuid.UUID{dummy.FluxComponent.ID},
			resource:    "component",
		},
		{
			// This tests now-t feature of date time
			// If this test fails, adjust relative time in query
			// for the expected result
			description: "component created_at now query with quotes",
			query:       `created_at>"now-2y"`,
			expectedIDs: []uuid.UUID{dummy.FluxComponent.ID},
			resource:    "component",
		},
		{
			description: "component prefix and suffix query",
			query:       `type=Kubernetes* type="*Pod"`,
			expectedIDs: []uuid.UUID{dummy.LogisticsUIPod.ID, dummy.LogisticsAPIPod.ID, dummy.LogisticsWorkerPod.ID},
			resource:    "component",
		},
		{
			description: "component complex not in query",
			query:       `type!="Application,Entity,Database,Kubernetes*,Flux*"`, // This covers all types in dummy components
			expectedIDs: []uuid.UUID{},
			resource:    "component",
		},
		{
			description: "config soft and limit query",
			query:       `name=node-* type=Kubernetes::Node limit=1 sort=name`,
			expectedIDs: []uuid.UUID{dummy.KubernetesNodeA.ID},
			resource:    "config",
		},
		{
			description: "config json query",
			query:       `config.metadata.name=node-a`,
			expectedIDs: []uuid.UUID{dummy.KubernetesNodeA.ID},
			resource:    "config",
		},
		{
			description: "config json integer query",
			query:       `config.spec.replicas=3`,
			expectedIDs: []uuid.UUID{dummy.LogisticsAPIDeployment.ID, dummy.LogisticsAPIReplicaSet.ID},
			resource:    "config",
		},
		{
			description: "config labels query",
			query:       `labels.account=flanksource labels.environment=production`,
			expectedIDs: []uuid.UUID{dummy.EKSCluster.ID, dummy.EC2InstanceB.ID},
			resource:    "config",
		},
		{
			description: "config labels exists query",
			query:       `name=node-a labels.account`,
			expectedIDs: []uuid.UUID{dummy.KubernetesNodeA.ID},
			resource:    "config",
		},
		{
			description: "config labels does not exist query",
			query:       `name=node-a !labels.storageprofile`,
			expectedIDs: []uuid.UUID{dummy.KubernetesNodeA.ID},
			resource:    "config",
		},
		{
			description: "config labels not equal query",
			query:       `labels.account=flanksource labels.environment!=production`,
			expectedIDs: []uuid.UUID{dummy.EC2InstanceA.ID},
			resource:    "config",
		},
		{
			description: "config labels multiple with ,",
			query:       `labels.account=flanksource labels.environment!=production,development`,
			expectedIDs: []uuid.UUID{dummy.EC2InstanceA.ID},
			resource:    "config",
		},
		{
			description: "config labels with a slash in the key",
			query:       `labels.topic/mission-control=true`,
			expectedIDs: []uuid.UUID{dummy.NginxIngressPod.ID},
			resource:    "config",
		},
		{
			description: "config labels with a quoted key",
			query:       `labels."topic/mission-control"=true`,
			expectedIDs: []uuid.UUID{dummy.NginxIngressPod.ID},
			resource:    "config",
		},
		{
			description: "config labels with dots in the key",
			query:       `labels.app.kubernetes.io/name=ingress-nginx`,
			expectedIDs: []uuid.UUID{dummy.NginxIngressPod.ID},
			resource:    "config",
		},
		{
			description: "config labels with a quoted key with dots",
			query:       `labels."app.kubernetes.io/name"=ingress-nginx`,
			expectedIDs: []uuid.UUID{dummy.NginxIngressPod.ID},
			resource:    "config",
		},
		{
			description: "config array query",
			query:       `config.spec.template.spec.containers[0].name=logistics-api`,
			expectedIDs: []uuid.UUID{dummy.LogisticsAPIDeployment.ID, dummy.LogisticsAPIReplicaSet.ID},
			resource:    "config",
		},
		{
			description: "config array query with integer matching",
			query:       `config.spec.template.spec.containers[0].ports[0].containerPort=80`,
			expectedIDs: []uuid.UUID{dummy.LogisticsAPIDeployment.ID, dummy.LogisticsAPIReplicaSet.ID},
			resource:    "config",
		},
		{
			description: "namespace | search | configs",
			query:       "namespace=missioncontrol type=Logistics::DB::RDS",
			expectedIDs: []uuid.UUID{dummy.LogisticsDBRDS.ID},
			resource:    "config",
		},
		{
			description: "name prefix | components",
			query:       "logistics-* type=Application",
			expectedIDs: []uuid.UUID{
				dummy.LogisticsAPI.ID,
				dummy.LogisticsUI.ID,
				dummy.LogisticsWorker.ID,
			},
			resource: "component",
		},
		{
			description: "name prefix | checks",
			query:       "logistics-* type=http",
			expectedIDs: []uuid.UUID{
				dummy.LogisticsAPIHomeHTTPCheck.ID,
				dummy.LogisticsAPIHealthHTTPCheck.ID,
			},
			resource: "checks",
		},
		{
			description: "name prefix | configs",
			query:       "node*",
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeA.ID,
				dummy.KubernetesNodeB.ID,
			},
			resource: "config",
		},
		{
			description: "type glob | configs",
			query:       "type=*Deploy* name=logistics*",
			expectedIDs: []uuid.UUID{
				dummy.LogisticsAPIDeployment.ID,
				dummy.LogisticsUIDeployment.ID,
				dummy.LogisticsWorkerDeployment.ID,
			},
			resource: "config",
		},
		{
			description: "tags value search",
			query:       "tags=us-east-1",
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeA.ID,
			},
			resource: "config",
		},
		{
			description: "tags value search negate",
			query:       "type=Kubernetes::Node tags!=aws",
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeAKSPool1.ID,
			},
			resource: "config",
		},
		{
			description: "tags prefix search",
			query:       "tags=us-*",
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeA.ID,
			},
			resource: "config",
		},
		{
			description: "tags suffix search",
			query:       "tags=*east-1",
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeA.ID,
			},
			resource: "config",
		},
		{
			description: "labels value search",
			query:       "labels=managed",
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeB.ID,
			},
			resource: "config",
		},
		{
			description: "properties unkeyed value search",
			query:       "properties=linux",
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeB.ID,
			},
			resource: "config",
		},
		{
			description: "properties unkeyed value search | prefix",
			query:       "properties=us-west*",
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeB.ID,
			},
			resource: "config",
		},
		{
			description: "properties unkeyed value search | glob",
			query:       "properties=*west*",
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeB.ID,
			},
			resource: "config",
		},
		{
			description: "properties keyed value search",
			query:       "properties.os=linux",
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeB.ID,
			},
			resource: "config",
		},
		{
			description: "should throw error for unsupported column",
			query:       "random=column",
			resource:    "config",
			err:         true,
			errMsg:      "not supported",
		},
		{
			description: "config changes by type",
			query:       "change_type=CREATE",
			expectedIDs: []uuid.UUID{
				uuid.MustParse(dummy.EKSClusterCreateChange.ID),
				uuid.MustParse(dummy.KubernetesNodeAChange.ID),
			},
			resource: "config_changes",
		},
		{
			description: "properties unkeyed value search | glob",
			query:       "properties=*west*",
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeB.ID,
			},
			resource: "config_summary",
		},
		{
			description: "properties keyed value search",
			query:       "properties.os=linux",
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeB.ID,
			},
			resource: "config_summary",
		},
		{
			description: "config labels not equal query",
			query:       `labels.account=flanksource labels.environment!=production`,
			expectedIDs: []uuid.UUID{dummy.EC2InstanceA.ID},
			resource:    "config_summary",
		},
		{
			description: "config labels multiple with ,",
			query:       `labels.account=flanksource labels.environment!=production,development`,
			expectedIDs: []uuid.UUID{dummy.EC2InstanceA.ID},
			resource:    "config_summary",
		},
		{
			description: "configs with changes",
			query:       `changes>0 type=Helm::Release`,
			expectedIDs: []uuid.UUID{
				dummy.NginxHelmRelease.ID,
				dummy.RedisHelmRelease.ID,
			},
			resource: "config_summary",
		},
		{
			description: "configs with analysis",
			query:       `analysis>0 type=Logistics::DB::RDS`,
			expectedIDs: []uuid.UUID{dummy.LogisticsDBRDS.ID},
			resource:    "config_summary",
		},
		// type defaults to "both" when not specified, so this returns
		// both hard and soft relationships
		{
			description: "related configs | outgoing direction",
			query:       fmt.Sprintf(`related="%s,direction=outgoing"`, dummy.KubernetesCluster.ID.String()),
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeA.ID,
				dummy.KubernetesNodeB.ID,
				dummy.KubernetesNodeAKSPool1.ID,
			},
			resource: "config",
		},
		{
			description: "related configs | incoming direction",
			query:       fmt.Sprintf(`related="%s,direction=incoming"`, dummy.KubernetesNodeA.ID.String()),
			expectedIDs: []uuid.UUID{
				dummy.KubernetesCluster.ID,
			},
			resource: "config",
		},
		{
			description: "related configs | all direction (default)",
			query:       fmt.Sprintf(`related=%s`, dummy.KubernetesNodeA.ID.String()),
			expectedIDs: []uuid.UUID{
				dummy.KubernetesCluster.ID,
			},
			resource: "config",
		},
		{
			description: "related configs | with depth limit",
			query:       fmt.Sprintf(`related="%s,direction=outgoing,depth=1"`, dummy.KubernetesCluster.ID.String()),
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeA.ID,
				dummy.KubernetesNodeB.ID,
				dummy.KubernetesNodeAKSPool1.ID,
			},
			resource: "config",
		},
		{
			description: "related configs | config_summary",
			query:       fmt.Sprintf(`related="%s,direction=outgoing"`, dummy.KubernetesCluster.ID.String()),
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeA.ID,
				dummy.KubernetesNodeB.ID,
				dummy.KubernetesNodeAKSPool1.ID,
			},
			resource: "config_summary",
		},
		{
			description: "related configs | invalid config id",
			query:       `related=invalid-uuid`,
			resource:    "config",
			err:         true,
			errMsg:      "invalid config ID",
		},
		{
			description: "related configs | invalid direction",
			query:       fmt.Sprintf(`related="%s,direction=invalid"`, dummy.KubernetesCluster.ID.String()),
			resource:    "config",
			err:         true,
			errMsg:      "invalid direction",
		},
		{
			description: "related configs | type=hard",
			query:       fmt.Sprintf(`related="%s,direction=outgoing,type=hard"`, dummy.KubernetesCluster.ID.String()),
			expectedIDs: []uuid.UUID{},
			resource:    "config",
		},
		{
			description: "related configs | type=soft",
			query:       fmt.Sprintf(`related="%s,direction=outgoing,type=soft"`, dummy.KubernetesCluster.ID.String()),
			expectedIDs: []uuid.UUID{
				dummy.KubernetesNodeA.ID,
				dummy.KubernetesNodeB.ID,
				dummy.KubernetesNodeAKSPool1.ID,
			},
			resource: "config",
		},
		{
			description: "related configs | invalid type",
			query:       fmt.Sprintf(`related="%s,type=invalid"`, dummy.KubernetesCluster.ID.String()),
			resource:    "config",
			err:         true,
			errMsg:      "invalid type",
		},
		{
			description: "deleted config",
			query:       `deleted>2000-01-01`,
			resource:    "config",
			expectedIDs: []uuid.UUID{
				dummy.NginxIngressPodDeleted.ID,
			},
		},
	}

	fmap := map[string]func(context.Context, int, ...types.ResourceSelector) ([]uuid.UUID, error){
		"config":         query.FindConfigIDsByResourceSelector,
		"component":      query.FindComponentIDs,
		"checks":         query.FindCheckIDs,
		"config_changes": query.FindConfigChangeIDsByResourceSelector,
		"config_summary": query.FindConfigItemSummaryIDsByResourceSelector,
	}

	uuidSliceToString := func(uuids []uuid.UUID) []string {
		return lo.Map(uuids, func(item uuid.UUID, _ int) string { return item.String() })
	}

	ginkgo.Describe("peg search", func() {
		for _, tt := range testData {
			ginkgo.It(tt.description, func() {
				f, ok := fmap[tt.resource]
				Expect(ok).To(BeTrue())
				ids, err := f(DefaultContext, -1, types.ResourceSelector{Search: tt.query})

				if tt.err {
					Expect(err).ToNot(BeNil())
					Expect(err.Error()).To(ContainSubstring(tt.errMsg))
				} else {
					Expect(err).To(BeNil())
					// We convert to strings slice for readable output
					Expect(uuidSliceToString(ids)).To(ConsistOf(uuidSliceToString(tt.expectedIDs)))
				}
			})
		}
	})
})
