package governance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"llm-wiki/internal/config"
	"llm-wiki/internal/document"
)

const governanceKnowID = "know_01arz3ndektsv4rrffq69g5faw"

func TestCheckReportsContentPackRulesAsWarnings(t *testing.T) {
	cfg := testConfig(t)
	policy := mustLoad(t, cfg)
	body := []byte("# Valid knowledge\n\nA self-contained conclusion.\n")
	doc := governedDoc(governanceKnowID, "Valid knowledge", body)
	if warnings := policy.Check(doc, nil, time.Now()); len(warnings) != 0 {
		t.Fatalf("valid knowledge produced warnings: %v", warnings)
	}
	for name, mutate := range map[string]func(*document.Document){
		"undeclared category": func(d *document.Document) { d.Metadata.Extra["category"] = "undeclared-domain" },
		"undeclared type":     func(d *document.Document) { d.Metadata.Type = "unknown" },
		"title/H1 mismatch":   func(d *document.Document) { d.Body = []byte("# Different\n") },
		"template variable":   func(d *document.Document) { d.Body = []byte("# Valid knowledge\n\n{{date}}\n") },
		"prompt comment":      func(d *document.Document) { d.Body = []byte("# Valid knowledge\n\n<!-- llm-wiki:prompt fill -->\n") },
		"missing footnote":    func(d *document.Document) { d.Body = []byte("# Valid knowledge\n\nClaim[^1].\n") },
		"missing required":    func(d *document.Document) { delete(d.Metadata.Extra, "description") },
		"bad date":            func(d *document.Document) { d.Metadata.Extra["review_on"] = "tomorrow" },
	} {
		copyDoc := *doc
		copyDoc.Metadata.Extra = cloneExtra(doc.Metadata.Extra)
		mutate(&copyDoc)
		if warnings := policy.Check(&copyDoc, nil, time.Now()); len(warnings) == 0 {
			t.Fatalf("%s produced no warning", name)
		}
	}
}

func TestContentPackAddsTypeCategoryAndFieldWithoutGoChanges(t *testing.T) {
	cfg := testConfig(t)
	policy := mustLoad(t, cfg)
	doc := governedDoc(governanceKnowID, "Data only extension", []byte("# Data only extension\n\nValidated by test content-pack data.\n"))
	if warnings := policy.Check(doc, nil, time.Now()); len(warnings) != 0 {
		t.Fatalf("data-declared type/category/field was flagged: %v", warnings)
	}
	doc.Metadata.Extra["confidence"] = "guessed"
	if warnings := policy.Check(doc, nil, time.Now()); len(warnings) != 1 || !strings.Contains(warnings[0], "confidence") {
		t.Fatalf("data-declared enum rule was not reported: %v", warnings)
	}
}

func TestContentPackVersionDifferenceDoesNotBlockLoading(t *testing.T) {
	cfg := testConfig(t)
	cfg.Template.Version = "1.0.1"
	if _, err := Load(cfg); err != nil {
		t.Fatalf("content pack version difference blocked loading: %v", err)
	}
}

func TestContentPackRejectsNonCurrentSchema(t *testing.T) {
	cfg := testConfig(t)
	data, err := os.ReadFile(cfg.ContentPackPath())
	if err != nil {
		t.Fatal(err)
	}
	var policy Policy
	if err := json.Unmarshal(data, &policy); err != nil {
		t.Fatal(err)
	}
	policy.SchemaVersion = PolicySchemaVersion + 1
	data, err = json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.ContentPackPath(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(cfg); err == nil {
		t.Fatal("non-current content pack schema was accepted")
	}
}

func TestContentPackRejectsSymlinkedPolicyAndReferences(t *testing.T) {
	t.Run("policy", func(t *testing.T) {
		cfg := testConfig(t)
		data, err := os.ReadFile(cfg.ContentPackPath())
		if err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(t.TempDir(), "content-pack.json")
		if err := os.WriteFile(outside, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(cfg.ContentPackPath()); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, cfg.ContentPackPath()); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(cfg); err == nil {
			t.Fatal("symlinked content pack was accepted")
		}
	})
	t.Run("template reference", func(t *testing.T) {
		cfg := testConfig(t)
		template := filepath.Join(cfg.Root, "templates", "knowledge", "record.md")
		if err := os.Remove(template); err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(t.TempDir(), "record.md")
		if err := os.WriteFile(outside, []byte("---\ntype: record\n---\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, template); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(cfg); err == nil {
			t.Fatal("symlinked content template reference was accepted")
		}
	})
}

func TestRelationsUseStableKnowledgeIDs(t *testing.T) {
	cfg := testConfig(t)
	policy := mustLoad(t, cfg)
	targetID := "know_01arz3ndektsv4rrffq69g5fax"
	target := governedDoc(targetID, "Target", []byte("# Target\n\nTarget body.\n"))
	source := governedDoc(governanceKnowID, "Source", []byte("# Source\n\nSource body.\n"))
	known := map[string]*document.Document{targetID: target, governanceKnowID: source}
	source.Metadata.Extra["related"] = []string{targetID}
	if warnings := policy.Check(source, known, time.Now()); len(warnings) != 0 {
		t.Fatalf("stable relation was flagged: %v", warnings)
	}
	source.Metadata.Extra["related"] = []string{"[[knowledge/record/target--" + targetID + "|Target]]"}
	if warnings := policy.Check(source, known, time.Now()); len(warnings) != 1 || !strings.Contains(warnings[0], "knowledge id") {
		t.Fatalf("wikilink was not reported: %v", warnings)
	}
	source.Metadata.Extra["related"] = []string{"know_01arz3ndektsv4rrffq69g5fay"}
	if warnings := policy.Check(source, known, time.Now()); len(warnings) != 1 || !strings.Contains(warnings[0], "does not exist") {
		t.Fatalf("missing target was not reported: %v", warnings)
	}
}

func TestReciprocalRelationsAreWarnings(t *testing.T) {
	cfg := testConfig(t)
	policy := mustLoad(t, cfg)
	newID, oldID := governanceKnowID, "know_01arz3ndektsv4rrffq69g5fax"
	newer := governedDoc(newID, "Newer", []byte("# Newer\n"))
	older := governedDoc(oldID, "Older", []byte("# Older\n"))
	newer.Metadata.Extra["replaces"] = []string{oldID}
	known := map[string]*document.Document{newID: newer, oldID: older}
	if warnings := policy.Check(newer, known, time.Now()); len(warnings) != 1 || !strings.Contains(warnings[0], "replaced_by") {
		t.Fatalf("missing reciprocal was not reported: %v", warnings)
	}
	older.Metadata.Extra["replaced_by"] = []string{newID}
	if warnings := policy.Check(newer, known, time.Now()); len(warnings) != 0 {
		t.Fatalf("symmetric relation was flagged: %v", warnings)
	}
}

func TestLifecycleUsesDeclaredFieldsAndToleratesMissingValues(t *testing.T) {
	cfg := testConfig(t)
	policy := mustLoad(t, cfg)
	meta := governedDoc(governanceKnowID, "Fact", []byte("# Fact\n")).Metadata
	meta.Extra["state"] = "contested"
	meta.Extra["review_on"] = "2026-01-01"
	assessment := policy.Lifecycle(meta, time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC))
	if assessment.Field != "state" || assessment.Lifecycle != "contested" || !assessment.Disputed || !assessment.ReviewDue || len(assessment.Warnings) != 2 {
		t.Fatalf("unexpected assessment %#v", assessment)
	}
	meta.Extra["state"] = "retired"
	if policy.RetrievalConstraints(meta).Active {
		t.Fatal("inactive lifecycle value stayed retrievable")
	}
	delete(meta.Extra, "state")
	meta.Extra["review_on"] = "not a date"
	if !policy.RetrievalConstraints(meta).Active || policy.Lifecycle(meta, time.Now()).Inactive {
		t.Fatal("missing or malformed lifecycle values must not hide knowledge")
	}
}

func mustLoad(t *testing.T, cfg *config.Instance) *Policy {
	t.Helper()
	policy, err := Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return policy
}

func testConfig(t *testing.T) *config.Instance {
	t.Helper()
	root := t.TempDir()
	cfg := config.DefaultInstance("governance", "wiki_01arz3ndektsv4rrffq69g5faz", time.Now())
	cfg.Root = root
	cfg.Template.Name = "test-pack"
	cfg.Template.Version = "1.0.0"
	for _, dir := range []string{cfg.KnowledgeDir(), filepath.Join(root, "templates", "knowledge"), filepath.Join(root, "workflows")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "templates", "knowledge", "record.md"), []byte("---\ntype: record\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "workflows", "query.md"), []byte("# Query\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := Policy{
		SchemaVersion: PolicySchemaVersion, Name: "test-pack", Version: "1.0.0",
		Categories: []NamedDefinition{{Name: "experimental-domain", Description: "A category added only in test data"}},
		Types:      []TypeRule{{Name: "record", Description: "A type added only in test data", Template: "templates/knowledge/record.md", Fields: []FieldRule{{Name: "confidence", Kind: "enum", Required: true, Values: []string{"verified", "estimated"}}}}},
		Knowledge: KnowledgeRules{
			Fields: []FieldRule{
				{Name: "category", Kind: "enum", Required: true, ValuesFrom: "categories"},
				{Name: "description", Kind: "string", Required: true},
				{Name: "state", Kind: "enum", Required: true, Values: []string{"current", "contested", "retired"}},
				{Name: "review_on", Kind: "date"},
			},
			Relations: []RelationRule{{Field: "related"}, {Field: "replaces", Reciprocal: "replaced_by"}, {Field: "replaced_by", Reciprocal: "replaces"}},
			Lifecycle: &LifecycleRule{Field: "state", InactiveValues: []string{"retired"}, DisputedValues: []string{"contested"}, ReviewAfterField: "review_on"},
			Quality:   QualityRules{RequireH1Title: true, RejectTemplateVariables: true, RejectPromptComments: true, RequireCompleteFootnotes: true},
		},
		Workflows: []WorkflowDefinition{{Name: "query", Path: "workflows/query.md"}},
	}
	data, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.ContentPackPath(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func governedDoc(id, title string, body []byte) *document.Document {
	return &document.Document{Metadata: document.Metadata{
		ID: id, Type: "record", Title: title,
		PublishedAt: "2026-08-09T00:00:00Z", UpdatedAt: "2026-08-09T00:00:00Z",
		Extra: map[string]any{
			"category": "experimental-domain", "description": "Description", "state": "current", "confidence": "verified",
		},
	}, Body: body}
}

func cloneExtra(source map[string]any) map[string]any {
	out := make(map[string]any, len(source))
	for key, value := range source {
		out[key] = value
	}
	return out
}
