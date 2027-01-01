package query

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/flanksource/commons/collections"
	"github.com/flanksource/commons/duration"
	"github.com/google/uuid"
	"github.com/patrickmn/go-cache"
	"github.com/samber/lo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/apimachinery/pkg/selection"

	clickyapi "github.com/flanksource/clicky/api"
	"github.com/flanksource/duty/api"
	"github.com/flanksource/duty/context"
	"github.com/flanksource/duty/models"
	"github.com/flanksource/duty/pkg/kube/labels"
	"github.com/flanksource/duty/query/grammar"
	"github.com/flanksource/duty/types"
)

type SearchResourcesRequest struct {
	// Limit the number of results returned per resource type
	Limit int `json:"limit"`

	// Timestamps, when true, populates CreatedAt/UpdatedAt/DeletedAt on each
	// selected resource. Off by default to keep responses lightweight.
	Timestamps bool `json:"timestamps,omitempty"`

	Canaries       []types.ResourceSelector `json:"canaries"`
	Checks         []types.ResourceSelector `json:"checks"`
	Components     []types.ResourceSelector `json:"components"`
	Configs        []types.ResourceSelector `json:"configs"`
	ConfigChanges  []types.ResourceSelector `json:"config_changes"`
	ConfigAnalysis []types.ResourceSelector `json:"config_analysis"`
	Playbooks      []types.ResourceSelector `json:"playbooks"`
	Connections    []types.ResourceSelector `json:"connections"`
}

type SearchResourcesResponse struct {
	Canaries       []SelectedResource `json:"canaries,omitempty"`
	Checks         []SelectedResource `json:"checks,omitempty"`
	Components     []SelectedResource `json:"components,omitempty"`
	Configs        []SelectedResource `json:"configs,omitempty"`
	ConfigChanges  []SelectedResource `json:"config_changes,omitempty"`
	ConfigAnalysis []SelectedResource `json:"config_analysis,omitempty"`
	Playbooks      []SelectedResource `json:"playbooks,omitempty"`
	Connections    []SelectedResource `json:"connections,omitempty"`
}

func (r *SearchResourcesResponse) GetIDs() []string {
	var ids []string
	ids = append(ids, lo.Map(r.Canaries, func(c SelectedResource, _ int) string { return c.ID })...)
	ids = append(ids, lo.Map(r.Checks, func(c SelectedResource, _ int) string { return c.ID })...)
	ids = append(ids, lo.Map(r.Configs, func(c SelectedResource, _ int) string { return c.ID })...)
	ids = append(ids, lo.Map(r.Components, func(c SelectedResource, _ int) string { return c.ID })...)
	ids = append(ids, lo.Map(r.ConfigChanges, func(c SelectedResource, _ int) string { return c.ID })...)
	ids = append(ids, lo.Map(r.ConfigAnalysis, func(c SelectedResource, _ int) string { return c.ID })...)
	ids = append(ids, lo.Map(r.Playbooks, func(c SelectedResource, _ int) string { return c.ID })...)
	ids = append(ids, lo.Map(r.Connections, func(c SelectedResource, _ int) string { return c.ID })...)
	return ids
}

type SelectedResource struct {
	ID        string            `json:"id"`
	Agent     string            `json:"agent"`
	Icon      string            `json:"icon,omitempty"`
	Name      string            `json:"name"`
	Namespace string            `json:"namespace"`
	Type      string            `json:"type"`
	Tags      map[string]string `json:"tags,omitempty"`
	CreatedAt *time.Time        `json:"created_at,omitempty"`
	UpdatedAt *time.Time        `json:"updated_at,omitempty"`
	DeletedAt *time.Time        `json:"deleted_at,omitempty"`
	// Health is populated for resource kinds that carry a health value
	// (configs, components, checks). Empty for other kinds.
	Health string `json:"health,omitempty"`
	// Status is the resource's free-form operational status (e.g. "Running",
	// "Pending"). Populated for configs and components.
	Status string `json:"status,omitempty"`
	// Severity is populated for resource kinds that carry a severity
	// (e.g. config insights). nil for other kinds.
	Severity *string `json:"severity,omitempty"`
}

// setTimestamps populates the resource's timestamps when req.Timestamps is set.
// Zero or nil times are left unset so omitempty keeps them out of the response.
func (req SearchResourcesRequest) setTimestamps(resource *SelectedResource, createdAt, updatedAt, deletedAt *time.Time) {
	if !req.Timestamps {
		return
	}
	resource.CreatedAt = nonZeroTime(createdAt)
	resource.UpdatedAt = nonZeroTime(updatedAt)
	resource.DeletedAt = nonZeroTime(deletedAt)
}

func nonZeroTime(t *time.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	return t
}

const MaxSearchResourcesLimit = 1000

func SearchResources(ctx context.Context, req SearchResourcesRequest) (*SearchResourcesResponse, error) {
	var output SearchResourcesResponse

	if req.Limit > MaxSearchResourcesLimit {
		return nil, api.Errorf(api.EINVALID, "limit %d exceeds the maximum allowed value of %d", req.Limit, MaxSearchResourcesLimit)
	}
	if req.Limit <= 0 {
		req.Limit = 100
	}

	// One at a time: ctx may be a transaction, whose single connection cannot run queries concurrently.
	searches := []func() error{
		func() error {
			if items, err := FindCanaries(ctx, req.Limit, req.Canaries...); err != nil {
				return err
			} else {
				for i := range items {
					resource := SelectedResource{
						ID:        items[i].GetID(),
						Agent:     items[i].AgentID.String(),
						Tags:      items[i].Labels,
						Name:      items[i].GetName(),
						Namespace: items[i].GetNamespace(),
						Type:      items[i].GetType(),
					}
					req.setTimestamps(&resource, &items[i].CreatedAt, items[i].UpdatedAt, items[i].DeletedAt)
					output.Canaries = append(output.Canaries, resource)
				}
			}

			return nil
		},

		func() error {
			if items, err := FindConfigsByResourceSelector(ctx, req.Limit, req.Configs...); err != nil {
				return err
			} else {
				for i := range items {
					resource := SelectedResource{
						ID:        items[i].GetID(),
						Agent:     items[i].AgentID.String(),
						Tags:      items[i].Tags,
						Name:      items[i].GetName(),
						Namespace: items[i].GetNamespace(),
						Type:      items[i].GetType(),
						Health:    string(lo.FromPtr(items[i].Health)),
						Status:    lo.FromPtr(items[i].Status),
					}
					req.setTimestamps(&resource, &items[i].CreatedAt, items[i].UpdatedAt, items[i].DeletedAt)
					output.Configs = append(output.Configs, resource)
				}
			}

			return nil
		},

		func() error {
			if items, err := FindComponents(ctx, req.Limit, req.Components...); err != nil {
				return err
			} else {
				for i := range items {
					resource := SelectedResource{
						ID:        items[i].GetID(),
						Agent:     items[i].AgentID.String(),
						Tags:      items[i].Labels,
						Name:      items[i].GetName(),
						Namespace: items[i].GetNamespace(),
						Type:      items[i].GetType(),
						Health:    string(lo.FromPtr(items[i].Health)),
						Status:    string(items[i].Status),
					}
					req.setTimestamps(&resource, &items[i].CreatedAt, items[i].UpdatedAt, items[i].DeletedAt)
					output.Components = append(output.Components, resource)
				}
			}

			return nil
		},

		func() error {
			if items, err := FindChecks(ctx, req.Limit, req.Checks...); err != nil {
				return err
			} else {
				for i := range items {
					resource := SelectedResource{
						ID:        items[i].GetID(),
						Agent:     items[i].AgentID.String(),
						Icon:      items[i].Icon,
						Tags:      items[i].Labels,
						Name:      items[i].GetName(),
						Namespace: items[i].GetNamespace(),
						Type:      items[i].GetType(),
						Health:    lo.Ternary(items[i].Status == models.CheckStatusHealthy, "healthy", "unhealthy"),
					}
					req.setTimestamps(&resource, items[i].CreatedAt, items[i].UpdatedAt, items[i].DeletedAt)
					output.Checks = append(output.Checks, resource)
				}
			}

			return nil
		},

		func() error {
			if items, err := FindConfigChangesByResourceSelector(ctx, req.Limit, req.ConfigChanges...); err != nil {
				return err
			} else {
				for i := range items {
					agentID := ""
					if items[i].AgentID != nil {
						agentID = items[i].AgentID.String()
					}
					resource := SelectedResource{
						ID:        items[i].GetID(),
						Agent:     agentID,
						Name:      items[i].GetName(),
						Namespace: items[i].GetNamespace(),
						Type:      items[i].GetType(),
					}
					req.setTimestamps(&resource, items[i].CreatedAt, nil, nil)
					output.ConfigChanges = append(output.ConfigChanges, resource)
				}
			}

			return nil
		},

		func() error {
			if items, err := FindConfigAnalysisByResourceSelector(ctx, req.Limit, req.ConfigAnalysis...); err != nil {
				return err
			} else {
				for i := range items {
					var severity *string
					if s := string(items[i].Severity); s != "" {
						severity = &s
					}
					resource := SelectedResource{
						ID:       items[i].ID.String(),
						Name:     items[i].Analyzer,
						Type:     string(items[i].AnalysisType),
						Status:   items[i].Status,
						Severity: severity,
					}
					req.setTimestamps(&resource, items[i].FirstObserved, items[i].LastObserved, nil)
					output.ConfigAnalysis = append(output.ConfigAnalysis, resource)
				}
			}

			return nil
		},

		func() error {
			if items, err := FindPlaybooksByResourceSelector(ctx, req.Limit, req.Playbooks...); err != nil {
				return err
			} else {
				for i := range items {
					resource := SelectedResource{
						ID:        items[i].GetID(),
						Name:      items[i].GetName(),
						Namespace: items[i].GetNamespace(),
						Type:      items[i].GetType(),
						Icon:      items[i].Icon,
					}
					req.setTimestamps(&resource, &items[i].CreatedAt, &items[i].UpdatedAt, items[i].DeletedAt)
					output.Playbooks = append(output.Playbooks, resource)
				}
			}

			return nil
		},

		func() error {
			if items, err := FindConnectionsByResourceSelector(ctx, req.Limit, req.Connections...); err != nil {
				return err
			} else {
				for i := range items {
					resource := SelectedResource{
						ID:        items[i].GetID(),
						Name:      items[i].GetName(),
						Namespace: items[i].GetNamespace(),
						Type:      items[i].GetType(),
					}
					req.setTimestamps(&resource, &items[i].CreatedAt, &items[i].UpdatedAt, nil)
					output.Connections = append(output.Connections, resource)
				}
			}

			return nil
		},
	}

	for _, search := range searches {
		if err := search(); err != nil {
			return nil, err
		}
	}

	return &output, nil
}

func SetResourceSelectorClause(
	ctx context.Context,
	resourceSelector types.ResourceSelector,
	query *gorm.DB,
	table string,
) (*gorm.DB, error) {
	searchSetAgent := false
	searchSetDeleted := false
	searchSetID := false

	qm, err := GetModelFromTable(table)
	if err != nil {
		return nil, fmt.Errorf("grammar parsing not implemented for table: %s", table)
	}

	if peg, err := resourceSelector.ToPeg(false); err != nil {
		return nil, err
	} else if peg != "" {
		qf, err := grammar.ParsePEG(peg)
		if err != nil {
			return nil, fmt.Errorf("error parsing grammar[%s]: %w", peg, err)
		}

		flatFields := grammar.FlatFields(qf)
		searchSetAgent = slices.ContainsFunc(flatFields, func(s string) bool {
			field := strings.ToLower(s)
			if alias, ok := qm.Aliases[field]; ok {
				field = alias
			}
			return field == "agent_id"
		})

		searchSetDeleted = slices.ContainsFunc(flatFields, func(s string) bool {
			field := strings.ToLower(s)
			if alias, ok := qm.Aliases[field]; ok {
				field = alias
			}
			return field == "deleted_at"
		})

		searchSetID = slices.ContainsFunc(flatFields, func(s string) bool {
			field := strings.ToLower(s)
			if alias, ok := qm.Aliases[field]; ok {
				field = alias
			}
			return field == "id"
		})

		var clauses []clause.Expression
		query, clauses, err = qm.Apply(ctx, *qf, query)
		if err != nil {
			return nil, fmt.Errorf("error applying query model: %w", err)
		}

		query = query.Clauses(clauses...)
	}

	if !resourceSelector.IncludeDeleted && !searchSetDeleted && qm.HasDeletedAt {
		query = query.Where("deleted_at IS NULL")
	}

	var agentID *uuid.UUID
	if !searchSetAgent && !searchSetID && qm.HasAgents {
		agentID, err = getAgentID(ctx, resourceSelector.Agent)
		if err != nil {
			return nil, err
		}

		if agentID != nil {
			query = query.Where("agent_id = ?", *agentID)
		}
	}

	if resourceSelector.Scope != "" {
		scope, err := getScopeID(ctx, resourceSelector.Scope, table, agentID)
		if err != nil {
			return nil, fmt.Errorf("error fetching scope: %w", err)
		}
		switch table {
		case "checks":
			query = query.Where("canary_id = ?", scope)
		case "config_items":
			query = query.Where("scraper_id = ?", scope)
		case "components":
			query = query.Where("topology_id = ?", scope)
		case "config_changes", "catalog_changes":
			query = query.Where("config_id = ?", scope)
		default:
			return nil, api.Errorf(api.EINVALID, "scope is not supported for %s", table)
		}
	}

	if len(resourceSelector.TagSelector) > 0 {
		if !qm.HasTags {
			return nil, api.Errorf(api.EINVALID, "tagSelector is not supported for table=%s", table)
		} else {
			parsedTagSelector, err := labels.Parse(resourceSelector.TagSelector)
			if err != nil {
				return nil, api.Errorf(api.EINVALID, "failed to parse tag selector: %v", err)
			}
			requirements, _ := parsedTagSelector.Requirements()
			for _, r := range requirements {
				query = jsonColumnRequirementsToSQLClause(query, "tags", r)
			}
		}
	}

	if len(resourceSelector.LabelSelector) > 0 {
		if !qm.HasLabels {
			return nil, api.Errorf(api.EINVALID, "labelSelector is not supported for table=%s", table)
		}

		parsedLabelSelector, err := labels.Parse(resourceSelector.LabelSelector)
		if err != nil {
			return nil, api.Errorf(api.EINVALID, "failed to parse label selector: %v", err)
		}
		requirements, _ := parsedLabelSelector.Requirements()
		for _, r := range requirements {
			query = jsonColumnRequirementsToSQLClause(query, "labels", r)
		}
	}

	if len(resourceSelector.FieldSelector) > 0 {
		parsedFieldSelector, err := labels.Parse(resourceSelector.FieldSelector)
		if err != nil {
			return nil, api.Errorf(api.EINVALID, "failed to parse field selector: %v", err)
		}

		requirements, _ := parsedFieldSelector.Requirements()
		for _, r := range requirements {
			query, err = applyFieldSelectorRequirement(ctx, query, qm, r)
			if err != nil {
				return nil, api.Errorf(api.EINVALID, "failed to apply field selector: %v", err)
			}
		}
	}

	if resourceSelector.Functions.ComponentConfigTraversal != nil {
		args := resourceSelector.Functions.ComponentConfigTraversal
		if table == "components" {
			query = query.Where("id IN (SELECT id from lookup_component_config_id_related_components(?))", args.ComponentID)
		}
	}

	return query, nil
}

func applyFieldSelectorRequirement(ctx context.Context, query *gorm.DB, qm QueryModel, requirement labels.Requirement) (*gorm.DB, error) {
	field := requirement.Key()
	resolvedField := strings.ToLower(field)
	if alias, ok := qm.Aliases[resolvedField]; ok {
		resolvedField = alias
	}

	knownField := slices.Contains(qm.Columns, resolvedField)
	if !knownField {
		for _, column := range qm.JSONMapColumns {
			if resolvedField == column || strings.HasPrefix(resolvedField, column+".") {
				knownField = true
				break
			}
		}
	}

	propertyField := qm.HasProperties && (resolvedField == "properties" || strings.HasPrefix(resolvedField, "properties."))
	if !knownField && !propertyField {
		field = "properties." + field
	}

	op := grammar.Eq
	switch requirement.Operator() {
	case selection.NotEquals, selection.NotIn:
		op = grammar.Neq
	case selection.GreaterThan:
		op = grammar.Gt
	case selection.LessThan:
		op = grammar.Lt
	case selection.Exists:
		op = grammar.Exists
	case selection.DoesNotExist:
		op = grammar.NotExists
	}

	qf := grammar.QueryField{
		Field: field,
		Op:    op,
		Value: strings.Join(requirement.Values().List(), ","),
	}
	query, clauses, err := qm.Apply(ctx, qf, query)
	if err != nil {
		return nil, err
	}
	return query.Clauses(clauses...), nil
}

// queryResourceSelector runs the given resourceSelector and returns the resource ids
func queryResourceSelector[T any](
	ctx context.Context,
	limit int,
	selectColumns []string,
	resourceSelector types.ResourceSelector,
	table string,
	clauses ...clause.Expression,
) ([]T, error) {
	if resourceSelector.IsEmpty() {
		return nil, nil
	}

	queryLogger := ctx.Logger.V(3)
	if ctx.Properties().On(false, "query.log") {
		queryLogger = ctx.Logger.V(0)
	}

	resourceSelector = resourceSelector.Canonical()

	// must create a deep copy to avoid mutating the original order of the select columns
	var selectColumnsCopy = make([]string, len(selectColumns))
	copy(selectColumnsCopy, selectColumns)
	sort.Strings(selectColumnsCopy)

	var dummy T
	cacheKey := fmt.Sprintf("%s-%s-%s-%d-%T", strings.Join(selectColumnsCopy, ","), table, resourceSelector.Hash(), limit, dummy)

	// Results filtered by row-level security aren't cached: the claim names Scopes, so a Scope whose membership changed
	// leaves the payload's fingerprint as it was, and a cached result would outlive the access it was listed under.
	cacheable := true
	if payload := ctx.RLSPayload(); payload != nil {
		cacheable = payload.Disable
		cacheKey += fmt.Sprintf("-rls-%s", payload.Fingerprint())
	}

	cacheToUse := getterCache
	if resourceSelector.Immutable() {
		cacheToUse = immutableCache
	}

	if cacheable && resourceSelector.Cache != "no-cache" {
		if val, ok := cacheToUse.Get(cacheKey); ok {
			if queryLogger.Enabled() {
				results := val.([]T)
				items := make([]any, len(results))
				for i, r := range results {
					items[i] = r
				}
				queryLogger.Infof("%s", querySelectorLog(resourceSelector, true, items, 0).ANSI())
			}
			return val.([]T), nil
		}
	}

	query := ctx.DB().Select(selectColumns).Table(table)
	if len(clauses) > 0 {
		query = query.Clauses(clauses...)
	}

	// Resource selector's limit gets higher priority
	if resourceSelector.Limit > 0 {
		query = query.Limit(resourceSelector.Limit)
	} else if limit > 0 {
		query = query.Limit(limit)
	}

	query, err := SetResourceSelectorClause(ctx, resourceSelector, query, table)
	if err != nil {
		if queryLogger.Enabled() {
			queryLogger.Infof("%s (error: %v)", resourceSelector.Pretty().ANSI(), err)
		}
		return nil, err
	}

	if ctx.Properties().String("log.level.resourceSelector", "") != "" {
		ctx.WithName("resourceSelector").Logger.WithValues("cacheKey", cacheKey).Tracef("query: %s", query.ToSQL(func(tx *gorm.DB) *gorm.DB {
			return tx.Find(&[]T{})
		}))
	}

	start := time.Now()
	var output []T
	if err := query.Find(&output).Error; err != nil {
		if queryLogger.Enabled() {
			queryLogger.Infof("%s (error: %v)", resourceSelector.Pretty().ANSI(), err)
		}
		return nil, err
	}

	if cacheable && resourceSelector.Cache != "no-store" {
		cacheDuration := cache.DefaultExpiration
		if len(output) == 0 {
			cacheDuration = time.Minute // if results weren't found, cache it shortly even on the immutable cache
		}

		if after, ok := strings.CutPrefix(resourceSelector.Cache, "max-age="); ok {
			d, err := duration.ParseDuration(after)
			if err != nil {
				return nil, err
			}

			cacheDuration = time.Duration(d)
		}

		cacheToUse.Set(cacheKey, output, cacheDuration)
	}
	if queryLogger.Enabled() {
		items := make([]any, len(output))
		for i, r := range output {
			items[i] = r
		}
		enriched := enrichItemsFromCache(ctx, items)
		queryLogger.Infof("%s", querySelectorLog(resourceSelector, false, enriched, time.Since(start)).ANSI())
	}

	return output, nil
}

// QueryLogSummary returns a short human-readable label for a query result item.
type QueryLogSummary interface {
	QueryLogSummary() string
}

func itemLogSummary(v any) string {
	if s, ok := v.(QueryLogSummary); ok {
		return s.QueryLogSummary()
	}
	if id, ok := v.(fmt.Stringer); ok {
		s := id.String()
		if len(s) > 10 {
			return s[:10]
		}
		return s
	}
	return fmt.Sprintf("%v", v)
}

func enrichItemsFromCache(ctx context.Context, items []any) []any {
	enriched := make([]any, len(items))
	for i, item := range items {
		if id, ok := item.(uuid.UUID); ok {
			if ci, err := ConfigItemFromCache(ctx, id.String()); err == nil {
				enriched[i] = ci
				continue
			}
		}
		enriched[i] = item
	}
	return enriched
}

func querySelectorLog(rs types.ResourceSelector, fromCache bool, items []any, elapsed time.Duration) clickyapi.Text {
	count := len(items)
	countStyle := "text-green-600"
	if count == 0 {
		countStyle = "text-red-600"
	}

	t := rs.Pretty()
	if fromCache {
		t = t.AddText(" (cache)", "text-gray-400")
	}
	t = t.AddText(" => ", "text-gray-400").
		AddText(fmt.Sprintf("%d", count), countStyle)

	const maxInline = 2
	if count > 0 {
		shown := items
		if len(shown) > maxInline {
			shown = shown[:maxInline]
		}
		var parts []string
		for _, item := range shown {
			parts = append(parts, itemLogSummary(item))
		}
		summary := strings.Join(parts, ", ")
		if count > maxInline {
			summary += fmt.Sprintf(", ...%d more", count-maxInline)
		}
		t = t.AddText(" ["+summary+"]", "text-gray-400")
	}

	if elapsed > 0 {
		t = t.AddText(fmt.Sprintf(" in %dms", elapsed.Milliseconds()), "text-gray-400")
	}
	return t
}

// jsonColumnRequirementsToGormClause converts a selector requirement into gorm clause expressions for a JSON column
func jsonColumnRequirementsToGormClause(column string, r labels.Requirement) []clause.Expression {
	var clauses []clause.Expression

	switch r.Operator() {
	case selection.Equals, selection.DoubleEquals:
		for val := range r.Values() {
			clauses = append(clauses, clause.Expr{
				SQL:  fmt.Sprintf("%s @> ?", column),
				Vars: []any{types.JSONStringMap{r.Key(): val}},
			})
		}
	case selection.NotEquals:
		for val := range r.Values() {
			clauses = append(clauses, clause.Expr{
				SQL:  fmt.Sprintf("%s->>'%s' != ?", column, r.Key()),
				Vars: []any{lo.Ternary[any](val == "nil", nil, val)},
			})
		}
	case selection.In:
		clauses = append(clauses, clause.Expr{
			SQL:  fmt.Sprintf("%s->>'%s' IN ?", column, r.Key()),
			Vars: []any{collections.MapKeys(r.Values())},
		})
	case selection.NotIn:
		clauses = append(clauses, clause.Expr{
			SQL:  fmt.Sprintf("%s->>'%s' NOT IN ?", column, r.Key()),
			Vars: []any{collections.MapKeys(r.Values())},
		})
	case selection.DoesNotExist:
		clauses = append(clauses, clause.Expr{
			SQL: fmt.Sprintf("%s->>'%s' IS NULL", column, r.Key()),
		})
	case selection.Exists:
		clauses = append(clauses, clause.Expr{
			SQL:  fmt.Sprintf("%s ? ?", column),
			Vars: []any{gorm.Expr("?"), r.Key()},
		})
	case selection.GreaterThan:
		for val := range r.Values() {
			clauses = append(clauses, clause.Expr{
				SQL:  fmt.Sprintf("%s->>'%s' > ?", column, r.Key()),
				Vars: []any{val},
			})
		}
	case selection.LessThan:
		for val := range r.Values() {
			clauses = append(clauses, clause.Expr{
				SQL:  fmt.Sprintf("%s->>'%s' < ?", column, r.Key()),
				Vars: []any{val},
			})
		}
	}

	return clauses
}

// jsonColumnRequirementsToSQLClause converts each selector requirement into a gorm SQL clause for a column
func jsonColumnRequirementsToSQLClause(q *gorm.DB, column string, r labels.Requirement) *gorm.DB {
	for _, c := range jsonColumnRequirementsToGormClause(column, r) {
		q = q.Clauses(c)
	}

	return q
}

// getScopeID takes either uuid or namespace/name and table to return the appropriate scope_id
func getScopeID(ctx context.Context, scope string, table string, agentID *uuid.UUID) (string, error) {
	// If scope is a valid uuid, return as is
	if _, err := uuid.Parse(scope); err == nil {
		return scope, nil
	}

	key := table + scope
	if cacheVal, exists := scopeCache.Get(key); exists {
		return cacheVal.(string), nil
	}

	parts := strings.Split(scope, "/")
	if len(parts) != 2 {
		return "", fmt.Errorf("scope should be either uuid or namespace/name format")
	}
	namespace, name := parts[0], parts[1]

	q := ctx.DB()
	switch table {
	case "checks":
		q = q.Table("canaries").Select("id").Where("name = ? AND namespace = ?", name, namespace)
	case "config_items":
		q = q.Table("config_scrapers").Select("id").Where("name = ?", namespace+"/"+name)
	case "components":
		q = q.Table("topologies").Select("id").Where("name = ? AND namespace = ?", name, namespace)
	case "config_changes":
		q = q.Table("config_items").Select("id").Where("name = ? AND namespace = ?", name, namespace)
	default:
		return "", api.Errorf(api.EINVALID, "scope is not supported for %s", table)
	}

	if agentID != nil {
		q = q.Where("agent_id = ?", *agentID)
	}

	var id string
	tx := q.Find(&id)
	if tx.RowsAffected != 1 {
		agentToLog := "all"
		if agentID != nil {
			agentToLog = agentID.String()
		}
		ctx.Warnf(
			"multiple agents returned for resource selector with [scope=%s, table=%s, agent=%s]",
			scope,
			table,
			agentToLog,
		)
	}
	if tx.Error != nil {
		return "", tx.Error
	}

	scopeCache.Set(key, id, cache.NoExpiration)
	return id, nil
}

func getAgentID(ctx context.Context, agent string) (*uuid.UUID, error) {
	if agent == "" {
		return &uuid.Nil, nil
	}
	if agent == "all" {
		return nil, nil
	}

	if uid, err := uuid.Parse(agent); err == nil {
		return &uid, nil
	}

	agentModel, err := FindCachedAgent(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("could not find agent[%s]: %w", agent, err)
	}
	return &agentModel.ID, nil
}

func queryTableWithResourceSelectors(
	ctx context.Context,
	table string,
	limit int,
	resourceSelectors ...types.ResourceSelector,
) ([]uuid.UUID, error) {
	var output []uuid.UUID

	for _, resourceSelector := range resourceSelectors {
		for _, expanded := range resourceSelector.Expand() {
			items, err := queryResourceSelector[uuid.UUID](ctx, limit, []string{"id"}, expanded, table)
			if err != nil {
				return nil, err
			}

			output = append(output, items...)
			if limit > 0 && len(output) >= limit {
				return output[:limit], nil
			}
		}
	}

	return output, nil
}

func QueryTableColumnsWithResourceSelectors[T any](
	ctx context.Context,
	table string,
	selectColumns []string,
	limit int,
	clauses []clause.Expression,
	resourceSelectors ...types.ResourceSelector,
) ([]T, error) {
	var output []T

	for _, resourceSelector := range resourceSelectors {
		for _, expanded := range resourceSelector.Expand() {
			items, err := queryResourceSelector[T](ctx, limit, selectColumns, expanded, table, clauses...)
			if err != nil {
				return nil, err
			}

			output = append(output, items...)
			if limit > 0 && len(output) >= limit {
				return output[:limit], nil
			}
		}
	}

	return output, nil
}
