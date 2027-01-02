package tests

import (
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/samber/lo"

	"github.com/flanksource/duty"
	"github.com/flanksource/duty/api"
	"github.com/flanksource/duty/models"
	"github.com/flanksource/duty/query"
	"github.com/flanksource/duty/rbac/membership"
	"github.com/flanksource/duty/rbac/policy"
	"github.com/flanksource/duty/types"
)

var _ = Describe("configs in Cedar", Ordered, func() {
	var created, scopes []uuid.UUID
	scraper := models.ConfigScraper{ID: uuid.New(), Name: "cedar-test", Namespace: "default", Spec: "{}", Source: models.SourceConfigFile}

	// save stores a config under others, the first being the root.
	save := func(item models.ConfigItem, under ...models.ConfigItem) models.ConfigItem {
		GinkgoHelper()
		item.ID, item.ConfigClass = uuid.New(), "CedarTest"
		item.Path = strings.Join(lo.Map(under, func(c models.ConfigItem, _ int) string { return c.ID.String() }), ".")
		if len(under) > 0 {
			item.ParentID = &under[len(under)-1].ID
		}
		Expect(DefaultContext.DB().Create(&item).Error).To(Succeed())
		created = append(created, item.ID)
		return item
	}
	scraped := func(configType, name, namespace string) models.ConfigItem {
		return models.ConfigItem{
			Type: &configType, Name: &name, ScraperID: lo.ToPtr(scraper.ID.String()),
			Tags: types.JSONStringMap{"cluster": "cedar", "namespace": namespace},
		}
	}
	scope := func(name string, selector types.ResourceSelector) {
		GinkgoHelper()
		row := models.Scope{ID: uuid.New(), Name: name, Namespace: "default", Targets: types.JSON(`[]`)}
		Expect(DefaultContext.DB().Create(&row).Error).To(Succeed())
		scopes = append(scopes, row.ID)
		_, err := membership.Rebuild(DefaultContext, row.ID, row.Targets, []membership.Target{{Type: policy.ResourceConfig, Selector: selector}})
		Expect(err).ToNot(HaveOccurred())
	}
	lookup := func(configType, name string) (*query.CedarEntity, error) {
		answers, err := query.CedarEntities(DefaultContext, []query.CedarUID{{Type: configType, ID: name}})
		if err != nil {
			return nil, err
		}
		Expect(answers).To(HaveLen(1))
		return answers[0].Entity, nil
	}

	var cluster, release models.ConfigItem

	BeforeAll(func() {
		Expect(DefaultContext.DB().Create(&scraper).Error).To(Succeed())
		cluster = save(models.ConfigItem{Type: lo.ToPtr("CedarKube::::Cluster"), Name: lo.ToPtr("cedar")})
		flux := save(scraped("Kubernetes::Namespace", "flux-system", "flux-system"), cluster)
		release = save(scraped("Kubernetes::HelmRelease", "shop", "flux-system"), cluster, flux)
		web := scraped("Kubernetes::Deployment", "web", "shop")
		web.Config = lo.ToPtr(`{"password": "hunter2"}`)
		deployment := save(web, cluster, flux, release)
		save(scraped("Kubernetes::Pod", "web-1", "shop"), cluster, flux, release, deployment)
		repository := scraped("GitHub::Repository", "acme/cedar", "")
		repository.Config = lo.ToPtr(`{"id": 1234567890, "private": true}`)
		save(repository)
		scope("cedar-shop", types.ResourceSelector{TagSelector: "cluster=cedar,namespace=shop"})
	})

	AfterAll(func() {
		Expect(DefaultContext.DB().Exec("UPDATE config_items SET parent_id = NULL WHERE id IN ?", created).Error).To(Succeed())
		Expect(DefaultContext.DB().Exec("DELETE FROM config_items WHERE id IN ?", created).Error).To(Succeed())
		Expect(DefaultContext.DB().Exec("DELETE FROM scopes WHERE id IN ?", scopes).Error).To(Succeed())
		Expect(DefaultContext.DB().Exec("DELETE FROM config_scrapers WHERE id = ?", scraper.ID).Error).To(Succeed())
	})

	It("are in everything above them and in their Scopes, and keep their config to themselves", func() {
		answers, err := query.CedarEntities(DefaultContext, []query.CedarUID{{Type: "Kubernetes::Deployment", ID: "cedar/shop/web"}})
		Expect(err).ToNot(HaveOccurred())
		document, err := json.Marshal(answers[0].Entity)
		Expect(err).ToNot(HaveOccurred())
		Expect(document).To(MatchJSON(`{
			"uid": {"type": "Kubernetes::Deployment", "id": "cedar/shop/web"},
			"attrs": {"name": "web"},
			"parents": [
				{"type": "CedarKube::Cluster", "id": "cedar"},
				{"type": "Kubernetes::HelmRelease", "id": "cedar/flux-system/shop"},
				{"type": "Kubernetes::Namespace", "id": "cedar/flux-system"},
				{"type": "RBAC::Scope", "id": "default/cedar-shop"}
			],
			"tags": {"cluster": "cedar", "namespace": "shop"}
		}`))
		Expect(answers[0].Revision).To(HaveLen(16))
	})

	It("include what a controller made for them", func() {
		pod, err := lookup("Kubernetes::Pod", "cedar/shop/web-1")
		Expect(err).ToNot(HaveOccurred())
		Expect(pod.Parents).To(ContainElements(
			query.CedarUID{Type: "Kubernetes::HelmRelease", ID: "cedar/flux-system/shop"},
			query.CedarUID{Type: "Kubernetes::Deployment", ID: "cedar/shop/web"},
		))
	})

	It("give a repository only for its name and ID together", func() {
		repository, err := lookup("GitHub::Repository", "acme/cedar-123456")
		Expect(err).ToNot(HaveOccurred())
		Expect(repository).ToNot(BeNil())
		for _, name := range []string{"acme/cedar-999999", "acme/cedar", "acme/other-123456", "acme/cedar-"} {
			repository, err := lookup("GitHub::Repository", name)
			Expect(err).ToNot(HaveOccurred())
			Expect(repository).To(BeNil(), name)
		}
	})

	It("answer a name that nothing has without an entity", func() {
		for _, uid := range []query.CedarUID{{Type: "Kubernetes::Deployment", ID: "cedar/shop/gone"}, {Type: "Kubernetes::Deployment", ID: "web"}, {Type: "No::Such", ID: "web"}} {
			entity, err := lookup(uid.Type, uid.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(entity).To(BeNil(), uid.String())
		}
	})

	It("ignore a config that no scraper made, which anybody who may edit the catalog can add", func() {
		forged := scraped("Kubernetes::Deployment", "forged", "shop")
		forged.ScraperID = nil
		save(forged, cluster, release)
		entity, err := lookup("Kubernetes::Deployment", "cedar/shop/forged")
		Expect(err).ToNot(HaveOccurred())
		Expect(entity).To(BeNil())

		double := scraped("Kubernetes::Deployment", "web", "shop")
		double.ScraperID = nil
		save(double, cluster)
		entity, err = lookup("Kubernetes::Deployment", "cedar/shop/web")
		Expect(err).ToNot(HaveOccurred())
		Expect(entity.Parents).To(ContainElement(query.CedarUID{Type: "Kubernetes::HelmRelease", ID: "cedar/flux-system/shop"}))
	})

	It("change their Scopes and revision as soon as a tag does", func() {
		uid := []query.CedarUID{{Type: "Kubernetes::HelmRelease", ID: "cedar/flux-system/shop"}}
		before, err := query.CedarEntities(DefaultContext, uid)
		Expect(err).ToNot(HaveOccurred())
		Expect(before[0].Entity.Parents).ToNot(ContainElement(HaveField("Type", query.CedarScopeType)))

		scope("cedar-team", types.ResourceSelector{TagSelector: "team=cedar"})
		Expect(DefaultContext.DB().Exec(`UPDATE config_items SET tags = tags || '{"team": "cedar"}' WHERE id = ?`, release.ID).Error).To(Succeed())
		after, err := query.CedarEntities(DefaultContext, uid)
		Expect(err).ToNot(HaveOccurred())
		Expect(after[0].Entity.Parents).To(ContainElement(query.CedarUID{Type: query.CedarScopeType, ID: "default/cedar-team"}))
		Expect(after[0].Revision).ToNot(Equal(before[0].Revision))
	})

	It("keep their name when they're made again", func() {
		old := save(scraped("Kubernetes::ConfigMap", "again", "shop"), cluster)
		Expect(DefaultContext.DB().Model(&models.ConfigItem{}).Where("id = ?", old.ID).Update("deleted_at", duty.Now()).Error).To(Succeed())
		save(scraped("Kubernetes::ConfigMap", "again", "shop"), cluster)
		entity, err := lookup("Kubernetes::ConfigMap", "cedar/shop/again")
		Expect(err).ToNot(HaveOccurred())
		Expect(entity).ToNot(BeNil())
	})

	It("are refused when two have the name, or something above them shares its name", func() {
		save(scraped("Kubernetes::Secret", "twice", "shop"), cluster)
		save(scraped("Kubernetes::Secret", "twice", "shop"), cluster)
		_, err := lookup("Kubernetes::Secret", "cedar/shop/twice")
		Expect(api.ErrorCode(err)).To(Equal(api.ECONFLICT))

		first := save(scraped("Kubernetes::Kustomization", "both", "shop"), cluster)
		save(scraped("Kubernetes::Kustomization", "both", "shop"), cluster)
		save(scraped("Kubernetes::Ingress", "below", "shop"), cluster, first)
		_, err = lookup("Kubernetes::Ingress", "cedar/shop/below")
		Expect(api.ErrorCode(err)).To(Equal(api.ECONFLICT))
	})

	It("give a schema of the types asked for and all they're found under", func() {
		release := save(scraped("CedarKube::Release", "schema", "shop"), cluster)
		save(scraped("CedarKube::Route", "schema", "shop"), cluster, release)
		save(scraped("CedarKube::Other", "schema", "shop"), cluster)

		schema, err := query.CedarSchema(DefaultContext, []string{"CedarKube::Route"})
		Expect(err).ToNot(HaveOccurred())
		Expect(schema).To(Equal(`namespace CedarKube {
  @configType("CedarKube::::Cluster")
  entity Cluster in [RBAC::Scope] = { name: String } tags String;
  entity Release in [CedarKube::Cluster, RBAC::Scope] = { name: String } tags String;
  entity Route in [CedarKube::Cluster, CedarKube::Release, RBAC::Scope] = { name: String } tags String;
}
namespace RBAC {
  entity Scope;
}
`))
		Expect(query.CedarSchema(DefaultContext, []string{"CedarKube::Rou*", "No::*"})).To(Equal(schema))
	})

	It("refuse a schema in which two config types have one name", func() {
		save(models.ConfigItem{Type: lo.ToPtr("CedarKube::Cluster"), Name: lo.ToPtr("other")})
		_, err := query.CedarSchema(DefaultContext, nil)
		Expect(api.ErrorCode(err)).To(Equal(api.ECONFLICT))
	})
})
