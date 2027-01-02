package query

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/samber/lo"
	"gorm.io/gorm"

	"github.com/flanksource/duty/api"
	"github.com/flanksource/duty/context"
	"github.com/flanksource/duty/models"
	"github.com/flanksource/duty/rbac/policy"
	"github.com/flanksource/duty/types"
)

// CedarUID names an entity in Cedar.
type CedarUID struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

func (u CedarUID) String() string { return fmt.Sprintf("%s::%q", u.Type, u.ID) }

func (u CedarUID) compare(other CedarUID) int {
	return strings.Compare(u.Type+"\x00"+u.ID, other.Type+"\x00"+other.ID)
}

// CedarEntity is a config in the JSON that Cedar reads entities from.
//
// Its parents are everything above it in the catalog and the Scopes it's in. The config itself isn't part of it.
type CedarEntity struct {
	UID     CedarUID            `json:"uid"`
	Attrs   CedarAttributes     `json:"attrs"`
	Parents []CedarUID          `json:"parents"`
	Tags    types.JSONStringMap `json:"tags"`
}

type CedarAttributes struct {
	Name string `json:"name"`
}

// CedarConfig is the answer to a CedarUID: its entity, or nil when no config has the name.
type CedarConfig struct {
	UID    CedarUID     `json:"uid"`
	Entity *CedarEntity `json:"entity"`

	// Revision changes when the entity does.
	Revision  string     `json:"revision,omitempty"`
	ScrapedAt *time.Time `json:"scraped_at,omitempty"`
}

// CedarEntities finds configs by their names in Cedar and returns an answer to each, in the same order.
//
// A name that several configs have is an error, whether it's the name asked for or that of something above it:
// a permit on the name is meant for only one of them.
//
// A config that no scraper made isn't found. Anybody who may edit the catalog can add one, under anything.
func CedarEntities(ctx context.Context, uids []CedarUID) ([]CedarConfig, error) {
	typesOf, err := cedarConfigTypes(ctx)
	if err != nil {
		return nil, err
	}

	answers := make([]CedarConfig, 0, len(uids))
	for _, uid := range uids {
		answer := CedarConfig{UID: uid}
		configs, err := cedarConfigsNamed(ctx, typesOf, []CedarUID{uid}, nil)
		if err != nil {
			return nil, err
		}
		if config, found := configs[uid]; found {
			if answer.Entity, err = cedarEntity(ctx, typesOf, uid, config); err != nil {
				return nil, err
			}
			if answer.Revision, err = cedarRevision(answer.Entity); err != nil {
				return nil, err
			}
			if answer.ScrapedAt, err = cedarScrapedAt(ctx, config.ID); err != nil {
				return nil, err
			}
		}
		answers = append(answers, answer)
	}
	return answers, nil
}

func cedarEntity(ctx context.Context, typesOf map[string][]string, uid CedarUID, config models.ConfigItem) (*CedarEntity, error) {
	ancestors := cedarPath(config)
	parents, err := cedarAncestors(ctx, ancestors)
	if err != nil {
		return nil, err
	}
	if _, err := cedarConfigsNamed(ctx, typesOf, parents, ancestors); err != nil {
		return nil, fmt.Errorf("above %s: %w", uid, err)
	}

	scopes, err := cedarScopes(ctx, config.ID)
	if err != nil {
		return nil, err
	}

	parents = append(parents, scopes...)
	slices.SortFunc(parents, CedarUID.compare)
	return &CedarEntity{
		UID:     uid,
		Attrs:   CedarAttributes{Name: lo.FromPtr(config.Name)},
		Parents: slices.Compact(parents),
		Tags:    lo.CoalesceMapOrEmpty(config.Tags),
	}, nil
}

// cedarConfigTypes returns the config types that each Cedar type stands for.
func cedarConfigTypes(ctx context.Context) (map[string][]string, error) {
	var configTypes []string
	err := ctx.DB().Model(&models.ConfigItem{}).Where("deleted_at IS NULL AND type IS NOT NULL").
		Distinct().Order("type").Pluck("type", &configTypes).Error
	if err != nil {
		return nil, fmt.Errorf("list config types: %w", err)
	}
	return lo.GroupBy(configTypes, CedarType), nil
}

// cedarConfigsNamed returns the config with each name, without an entry for a name that no config has.
// It only considers configs that a scraper made, and those with the given ids.
func cedarConfigsNamed(ctx context.Context, typesOf map[string][]string, uids []CedarUID, ids []uuid.UUID) (map[CedarUID]models.ConfigItem, error) {
	found := make(map[CedarUID]models.ConfigItem)
	for _, uid := range uids {
		if len(typesOf[uid.Type]) == 0 {
			continue
		}

		// The name in Cedar ends with the config's own, except for a repository's, which its ID follows.
		name := uid.ID
		if uid.Type == cedarRepositoryType {
			name = name[:max(strings.LastIndex(name, "-"), 0)]
		}
		var candidates []models.ConfigItem
		err := cedarColumns(ctx).Where("deleted_at IS NULL AND type IN ?", typesOf[uid.Type]).
			Where("name <> '' AND right(?::text, length(name)) = name", name).
			Where("scraper_id IS NOT NULL OR id IN ?", append([]uuid.UUID{uuid.Nil}, ids...)).Find(&candidates).Error
		if err != nil {
			return nil, fmt.Errorf("find %s: %w", uid, err)
		}

		for _, config := range candidates {
			if CedarName(config) != uid.ID {
				continue
			}
			if other, taken := found[uid]; taken && other.ID != config.ID {
				return nil, api.Errorf(api.ECONFLICT, "%s is the name of two configs, %s and %s", uid, other.ID, config.ID)
			}
			found[uid] = config
		}
	}
	return found, nil
}

// cedarColumns selects what a config's name and entity are made of. Of the config itself that's only a repository's ID.
func cedarColumns(ctx context.Context) *gorm.DB {
	return ctx.DB().Model(&models.ConfigItem{}).Select(
		"id, type, name, tags, path, CASE WHEN type = ? THEN jsonb_build_object('id', config->'id')::text END AS config", cedarRepositoryType)
}

// cedarPath are the ids in a config's path.
func cedarPath(config models.ConfigItem) []uuid.UUID {
	return lo.FilterMap(strings.Split(config.Path, "."), func(id string, _ int) (uuid.UUID, bool) {
		parsed, err := uuid.Parse(id)
		return parsed, err == nil && parsed != config.ID
	})
}

// cedarAncestors names the live configs among the ids. One that can't be named can't be granted on, so it's left out.
func cedarAncestors(ctx context.Context, ids []uuid.UUID) ([]CedarUID, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	var ancestors []models.ConfigItem
	if err := cedarColumns(ctx).Where("deleted_at IS NULL AND id IN ?", ids).Find(&ancestors).Error; err != nil {
		return nil, fmt.Errorf("name the configs of a path: %w", err)
	}
	return lo.FilterMap(ancestors, func(ancestor models.ConfigItem, _ int) (CedarUID, bool) {
		uid := CedarUID{Type: CedarType(lo.FromPtr(ancestor.Type)), ID: CedarName(ancestor)}
		return uid, uid.ID != ""
	}), nil
}

func cedarScopes(ctx context.Context, id uuid.UUID) ([]CedarUID, error) {
	var scopes []models.Scope
	err := ctx.DB().Select("DISTINCT scopes.namespace, scopes.name").
		Joins("JOIN scope_members m ON m.scope_id = scopes.id").
		Where("m.resource_type = ? AND (m.resource_id = ? OR m.resource_id IS NULL)", policy.ResourceConfig, id).
		Where("scopes.deleted_at IS NULL AND scopes.error IS NULL").Find(&scopes).Error
	if err != nil {
		return nil, fmt.Errorf("find the scopes of %s: %w", id, err)
	}
	return lo.Map(scopes, func(scope models.Scope, _ int) CedarUID {
		return CedarUID{Type: CedarScopeType, ID: path.Join(scope.Namespace, scope.Name)}
	}), nil
}

func cedarScrapedAt(ctx context.Context, id uuid.UUID) (*time.Time, error) {
	var scraped []models.ConfigItemLastScrapedTime
	if err := ctx.DB().Where("config_id = ?", id).Find(&scraped).Error; err != nil {
		return nil, fmt.Errorf("find when %s was scraped: %w", id, err)
	}
	if len(scraped) == 0 {
		return nil, nil
	}
	return scraped[0].LastScrapedTime, nil
}

func cedarRevision(entity *CedarEntity) (string, error) {
	document, err := json.Marshal(entity)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(document)
	return hex.EncodeToString(sum[:8]), nil
}

// CedarSchema writes a Cedar schema of the config types in the catalog that match any of the patterns, such as
// Kubernetes::* or AWS::EC2::Instance, and of everything they have been found under. No pattern means all types.
func CedarSchema(ctx context.Context, patterns []string) (string, error) {
	typesOf, err := cedarConfigTypes(ctx)
	if err != nil {
		return "", err
	}
	for kind, configTypes := range typesOf {
		if len(configTypes) > 1 {
			return "", api.Errorf(api.ECONFLICT, "config types %s are all %s in Cedar", strings.Join(configTypes, ", "), kind)
		}
	}

	var found []struct{ Child, Parent string }
	if err := ctx.DB().Raw(`
		WITH placed AS (
			SELECT DISTINCT type, path FROM config_items
			WHERE deleted_at IS NULL AND type IS NOT NULL AND path <> ''
		), above AS (
			SELECT DISTINCT placed.type, CASE WHEN segment ~ '^[0-9a-f-]{36}$' THEN segment::uuid END AS id
			FROM placed, unnest(string_to_array(placed.path, '.')) AS segment
		)
		SELECT DISTINCT above.type AS child, parent.type AS parent
		FROM above JOIN config_items parent ON parent.id = above.id
		WHERE parent.deleted_at IS NULL AND parent.type IS NOT NULL`).Scan(&found).Error; err != nil {
		return "", fmt.Errorf("list what config types are found under: %w", err)
	}
	parents := make(map[string][]string)
	for _, pair := range found {
		child := CedarType(pair.Child)
		parents[child] = append(parents[child], CedarType(pair.Parent))
	}

	var included []string
	add := func(kind string) {
		if kind != "" && !slices.Contains(included, kind) {
			included = append(included, kind)
		}
	}
	for _, kind := range lo.Keys(typesOf) {
		if len(patterns) == 0 || slices.ContainsFunc(patterns, func(p string) bool { return cedarTypeMatches(p, kind) }) {
			add(kind)
		}
	}
	for i := 0; i < len(included); i++ {
		for _, parent := range parents[included[i]] {
			add(parent)
		}
	}
	slices.Sort(included)
	return writeCedarSchema(included, parents, typesOf), nil
}

// cedarTypeMatches reports whether a type is the pattern, or starts with it up to a final asterisk.
func cedarTypeMatches(pattern, kind string) bool {
	if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(kind, prefix)
	}
	return pattern == kind || CedarType(pattern) == kind
}

func writeCedarSchema(included []string, parents, typesOf map[string][]string) string {
	byNamespace := lo.GroupBy(append(slices.Clone(included), CedarScopeType), func(kind string) string {
		return kind[:strings.LastIndex(kind, "::")]
	})
	namespaces := lo.Keys(byNamespace)
	slices.Sort(namespaces)

	var out bytes.Buffer
	for _, namespace := range namespaces {
		fmt.Fprintf(&out, "namespace %s {\n", namespace)
		for _, kind := range byNamespace[namespace] {
			name := strings.TrimPrefix(kind, namespace+"::")
			if kind == CedarScopeType {
				fmt.Fprintf(&out, "  entity %s;\n", name)
				continue
			}
			if original := typesOf[kind]; len(original) == 1 && original[0] != kind {
				fmt.Fprintf(&out, "  @configType(%q)\n", original[0])
			}
			in := append(slices.Clone(parents[kind]), CedarScopeType)
			slices.Sort(in)
			fmt.Fprintf(&out, "  entity %s in [%s] = { name: String } tags String;\n", name, strings.Join(slices.Compact(in), ", "))
		}
		out.WriteString("}\n")
	}
	return out.String()
}
