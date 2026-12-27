package architecture_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"llm-wiki/internal/app"
	"llm-wiki/internal/config"
	"llm-wiki/internal/governance"
	"llm-wiki/internal/inbox"
	indexstore "llm-wiki/internal/index"
	"llm-wiki/internal/skill"
	"llm-wiki/internal/templates"
)

func TestFirstPartyContractsMatchCurrentVersions(t *testing.T) {
	if app.ProtocolVersion != 1 || config.CurrentSchema != 1 || governance.PolicySchemaVersion != 2 ||
		inbox.BatchSchemaVersion != 1 || indexstore.SchemaVersion != 2 || indexstore.QueryPlannerVersion != "1" {
		t.Fatalf("first-party contract versions must match the current contract: response=%d instance=%d content_pack=%d inbox_batch=%d index=%d planner=%s",
			app.ProtocolVersion, config.CurrentSchema, governance.PolicySchemaVersion,
			inbox.BatchSchemaVersion, indexstore.SchemaVersion, indexstore.QueryPlannerVersion)
	}

	manifest, err := templates.LoadManifest("personal")
	if err != nil {
		t.Fatal(err)
	}
	if manifest.SchemaVersion != 1 || manifest.Version != "3.0.0" {
		t.Fatalf("personal manifest must match the current version: %#v", manifest)
	}
	policyData, err := templates.ReadFile("personal", manifest.ContentPack)
	if err != nil {
		t.Fatal(err)
	}
	var policy governance.Policy
	if err := json.Unmarshal(policyData, &policy); err != nil {
		t.Fatal(err)
	}
	if policy.SchemaVersion != governance.PolicySchemaVersion || policy.Version != manifest.Version {
		t.Fatalf("personal policy must match the current version: %#v", policy)
	}
	if skill.SkillVersion != "1.2.0" {
		t.Fatalf("skill content must match the current version: %s", skill.SkillVersion)
	}
}

func TestSchemaAuthoritiesMatchCurrentVersions(t *testing.T) {
	root := repositoryRoot(t)
	for name, version := range map[string]int{"content-pack": governance.PolicySchemaVersion, "instance": config.CurrentSchema, "response": app.ProtocolVersion} {
		schema := readSchema(t, filepath.Join(root, "schemas", name+".schema.json"))
		assertJSONSchemaVersion(t, schema, name, version)
	}
	// Frontmatter is plain Markdown metadata without a version field.
	frontmatter := readSchema(t, filepath.Join(root, "schemas", "frontmatter.schema.json"))
	variants, ok := frontmatter["oneOf"].([]any)
	if !ok || len(variants) == 0 {
		t.Fatal("frontmatter schema has no variants")
	}
	for index, variant := range variants {
		properties, _ := variant.(map[string]any)["properties"].(map[string]any)
		if _, versioned := properties["schema_version"]; versioned {
			t.Fatalf("frontmatter oneOf[%d] must not declare schema_version", index)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "schemas", "promotion.schema.json")); !os.IsNotExist(err) {
		t.Fatal("promotion schema must not exist")
	}
}

func readSchema(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	if want := "https://llm-wiki.dev/schemas/" + filepath.Base(path); schema["$id"] != want {
		t.Fatalf("schema id mismatch for %s: %v", path, schema["$id"])
	}
	return schema
}

func assertJSONSchemaVersion(t *testing.T, value any, label string, want int) {
	t.Helper()
	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("schema object is invalid: %s", label)
	}
	properties, ok := object["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties are missing: %s", label)
	}
	version, ok := properties["schema_version"].(map[string]any)
	if !ok || version["const"] != float64(want) {
		t.Fatalf("schema_version must match the current contract: %s: %#v", label, version)
	}
}
