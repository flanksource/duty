package query

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/samber/lo"

	"github.com/flanksource/duty/models"
)

// CedarScopeType is the Cedar entity type of a Scope. It isn't a config type: the Scope resources that are scraped
// from a cluster are configs of type MissionControl::Scope.
const CedarScopeType = "RBAC::Scope"

// cedarRepositoryType is the config type whose name carries a prefix of the repository's ID.
const cedarRepositoryType = "GitHub::Repository"

// cedarRepositoryDigits is how many digits of its ID follow a repository's name.
const cedarRepositoryDigits = 6

// cedarLocation is a tag that says where a config is, and the type of the config that it names.
type cedarLocation struct{ tag, of string }

// cedarLocations are the tags that precede the name of a config, by the first part of its type.
var cedarLocations = map[string][]cedarLocation{
	"AWS":            {{"account", "AWS::Account"}, {"region", "AWS::Region"}},
	"Azure":          {{"subscriptionName", "Azure::SUBSCRIPTION"}, {"resourceGroup", "Azure::MICROSOFT_RESOURCES_RESOURCEGROUPS"}},
	"Cloudflare":     {{"account", "Cloudflare::Account"}},
	"Crossplane":     {{"cluster", ""}, {"namespace", ""}},
	"GCP":            {{"project", "GCP::Project"}, {"region", "GCP::Region"}},
	"GitHubAction":   {{"org", ""}},
	"Kubernetes":     {{"cluster", "Kubernetes::Cluster"}, {"namespace", "Kubernetes::Namespace"}},
	"MissionControl": {{"cluster", ""}, {"namespace", ""}},
}

var cedarReservedWords = []string{"true", "false", "if", "then", "else", "in", "like", "has", "is", "__cedar"}

var cedarReservedTypes = []string{"Action", "Bool", "Boolean", "Entity", "Extension", "Long", "Record", "Set", "String"}

// CedarType is the Cedar entity type of a config type. It's the config type itself when Cedar accepts that as a name.
//
// Empty parts are dropped (AWS::::Account => AWS::Account) and characters that Cedar doesn't accept become
// underscores. A type without a provider gets the namespace Config, because Cedar refuses a type without a
// namespace that has the name of another with one.
func CedarType(configType string) string {
	parts := lo.Compact(strings.Split(configType, "::"))
	for i, part := range parts {
		parts[i] = cedarIdentifier(part)
	}
	if len(parts) == 0 {
		return ""
	}
	if last := len(parts) - 1; slices.Contains(cedarReservedTypes, parts[last]) {
		parts[last] += "_"
	}
	if len(parts) == 1 {
		parts = []string{"Config", parts[0]}
	}
	return strings.Join(parts, "::")
}

func cedarIdentifier(part string) string {
	part = strings.Map(func(r rune) rune {
		if r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return r
		}
		return '_'
	}, part)
	if part[0] >= '0' && part[0] <= '9' {
		part = "_" + part
	}
	if slices.Contains(cedarReservedWords, part) {
		part += "_"
	}
	return part
}

// CedarName is the name of a config in Cedar: where it is, then its own name, such as prod/shop/web.
// It's empty for a config that can't be named.
func CedarName(config models.ConfigItem) string {
	name, kind := lo.FromPtr(config.Name), CedarType(lo.FromPtr(config.Type))
	if name == "" || kind == "" {
		return ""
	}
	if kind == cedarRepositoryType {
		return cedarRepositoryName(name, lo.FromPtr(config.Config))
	}

	provider, _, _ := strings.Cut(kind, "::")
	var parts []string
	for _, location := range cedarLocations[provider] {
		if value := config.Tags[location.tag]; value != "" && location.of != kind {
			parts = append(parts, value)
		}
	}
	return strings.Join(append(parts, name), "/")
}

// cedarRepositoryName is a repository's full name and the first digits of its ID. Somebody else can take over the
// name of a repository that was renamed or deleted, but not its ID.
func cedarRepositoryName(fullName, config string) string {
	var repository struct {
		ID json.Number `json:"id"`
	}
	if err := json.Unmarshal([]byte(config), &repository); err != nil || repository.ID == "" {
		return ""
	}
	id := repository.ID.String()
	return fullName + "-" + id[:min(len(id), cedarRepositoryDigits)]
}
