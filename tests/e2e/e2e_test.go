package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"llm-wiki/internal/app"
	"llm-wiki/internal/document"
	"llm-wiki/internal/inbox"
	indexstore "llm-wiki/internal/index"
	"llm-wiki/internal/publish"
	"llm-wiki/internal/templates"
	"llm-wiki/internal/vault"
)

func TestSelfUpdateDryRunDoesNotModifyVault(t *testing.T) {
	vaultRoot := filepath.Join(t.TempDir(), "wiki")
	if _, err := vault.Init(vault.InitOptions{Path: vaultRoot, Name: "update-dry-run", Template: "personal"}); err != nil {
		t.Fatal(err)
	}
	before := snapshotFiles(t, vaultRoot)

	var stdout, stderr bytes.Buffer
	command := app.NewRootCommandWithIO(strings.NewReader(""), &stdout, &stderr)
	command.SetArgs([]string{"update", "--wiki", vaultRoot, "--dry-run", "--json", "--no-interactive"})
	if err := command.Execute(); err != nil {
		t.Fatalf("update dry-run: %v stderr=%s", err, stderr.String())
	}
	var response app.Response
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if !response.OK || response.Command != "update" || response.Warnings == nil || response.AffectedFiles == nil || len(response.AffectedFiles) != 0 {
		t.Fatalf("unexpected update response %#v", response)
	}
	after := snapshotFiles(t, vaultRoot)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("update dry-run changed Vault\nbefore=%#v\nafter=%#v", before, after)
	}
}

func snapshotFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(relative)] = string(data)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func TestNoObsidianFullLifecycleAndRebuildEquivalence(t *testing.T) {
	for _, layout := range []string{"date-note", "item-payload"} {
		t.Run(layout, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "personal-wiki")
			initialized, err := vault.Init(vault.InitOptions{Path: root, Name: "personal", Template: "personal"})
			if err != nil {
				t.Fatal(err)
			}
			cfg := initialized.Config
			if _, err := os.Stat(filepath.Join(root, ".obsidian")); !os.IsNotExist(err) {
				t.Fatalf("init unexpectedly required .obsidian: %v", err)
			}
			var id, itemRel string
			if layout == "date-note" {
				added, err := inbox.Add(cfg, inbox.AddOptions{Input: "-", Name: "source.txt", Source: "user", Stdin: bytes.NewBufferString("Stable IR separates compiler components."), Now: time.Unix(100, 0).UTC()})
				if err != nil {
					t.Fatal(err)
				}
				id, itemRel = added[0].ID, added[0].ItemPath
			} else {
				// Literal output from the original item/payload format, including keys the
				// current tool no longer writes. Raw payload frontmatter is not an Inbox record.
				id = "inbox_01arz3ndektsv4rrffq69g5fav"
				itemDir := filepath.Join(cfg.Paths.Inbox, "2026", "08", id)
				if err := os.MkdirAll(filepath.Join(root, itemDir, "payload"), 0o700); err != nil {
					t.Fatal(err)
				}
				item := fmt.Sprintf("---\nschema_version: 1\nid: %s\ntitle: Stable IR input\nstatus: pending\nsource: user\ncaptured_at: 2026-08-01T00:00:00Z\ncontent_hash: %s\nmedia_type: text/markdown\noriginal_name: source.md\npayload: payload/source.md\npayload_hash: %s\npayload_bytes: 3\ncustom_context: preserved\n---\nStable IR separates compiler components.", id, document.HashBytes([]byte("old body")), document.HashBytes([]byte("old")))
				if err := os.WriteFile(filepath.Join(root, itemDir, "item.md"), []byte(item), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, itemDir, "payload", "source.md"), []byte("---\nschema_version: [raw unfinished frontmatter\n---\nEdited compiler source material."), 0o600); err != nil {
					t.Fatal(err)
				}
				itemRel = filepath.Join(itemDir, "item.md")
			}
			// Inbox is freely editable and movable before publication.
			itemPath := filepath.Join(root, itemRel)
			itemBytes, err := os.ReadFile(itemPath)
			if err != nil {
				t.Fatal(err)
			}
			itemBytes = bytes.ReplaceAll(itemBytes, []byte("Stable IR separates compiler components."), []byte("Stable IR separates frontends and backends."))
			moved := filepath.Join(filepath.Dir(itemPath), "自由整理.md")
			if err := os.WriteFile(itemPath, itemBytes, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(itemPath, moved); err != nil {
				t.Fatal(err)
			}
			beforeRead := snapshotFiles(t, root)
			current, err := inbox.Show(cfg, id)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(beforeRead, snapshotFiles(t, root)) {
				t.Fatal("reading Inbox migrated or rewrote existing files")
			}

			work := t.TempDir()
			draft := filepath.Join(work, "draft.md")
			if err := os.WriteFile(draft, []byte("---\ntype: note\ncategory: development\ntitle: Stable IR\ndescription: Stable compiler boundary\nlifecycle: current\ninbox_ids: ["+id+"]\n---\n# Stable IR\n\nStable IR separates compiler frontends, optimizers, and backends.\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			preview, err := publish.Publish(cfg, publish.Options{Drafts: []string{draft}, DryRun: true, Now: time.Unix(200, 0).UTC()})
			if err != nil || !reflect.DeepEqual(beforeRead, snapshotFiles(t, root)) {
				t.Fatalf("dry-run failed or wrote files: %v", err)
			}
			published, err := publish.Publish(cfg, publish.Options{Drafts: []string{draft}, Now: time.Unix(300, 0).UTC()})
			if err != nil {
				t.Fatal(err)
			}
			knowledgeID := published.Items[0].KnowledgeID
			// The preview id is only for display; a create gets its final id when written.
			if preview.Items[0].Operation != "create" || published.Items[0].Operation != "create" || !strings.HasPrefix(published.Items[0].Path, "knowledge/note/stable-ir--") || !document.ValidID("know", knowledgeID) {
				t.Fatalf("published target differs from the confirmed preview: %#v %#v", preview.Items[0], published.Items[0])
			}
			if _, err := indexstore.Rebuild(cfg); err != nil {
				t.Fatal(err)
			}
			processed, err := inbox.Show(cfg, id)
			if err != nil || processed.Metadata.Status != "processed" || processed.Path != moved || processed.Metadata.Payload != current.Metadata.Payload ||
				!reflect.DeepEqual(processed.Metadata.Extra, current.Metadata.Extra) || !reflect.DeepEqual(processed.Metadata.KnowledgeIDs, []string{knowledgeID}) {
				t.Fatalf("publishing migrated or broke Inbox material: %#v %v", processed, err)
			}
			before, err := indexstore.Search(cfg, "compiler frontends backends", indexstore.SearchOptions{Limit: 8})
			if err != nil || len(before.Candidates) == 0 || before.Candidates[0].KnowledgeID != knowledgeID {
				t.Fatalf("query before clean failed: %#v %v", before, err)
			}
			cleaned, err := inbox.Clean(cfg, inbox.CleanOptions{IDs: []string{id}, Yes: true})
			if err != nil || cleaned.Deleted != 1 {
				t.Fatalf("processed clean failed: %#v %v", cleaned, err)
			}
			doc, err := document.FindByID(cfg.KnowledgeDir(), knowledgeID)
			if err != nil || !reflect.DeepEqual(doc.Metadata.InboxIDs, []string{id}) {
				t.Fatalf("Knowledge lost its source reference: %#v %v", doc, err)
			}
			if err := doc.Validate("knowledge"); err != nil {
				t.Fatalf("published Knowledge is not independently valid: %v", err)
			}
			if layout == "item-payload" {
				// The payload is copied next to the knowledge file and survives Inbox cleanup.
				if len(doc.Metadata.Attachments) != 1 {
					t.Fatalf("payload was not attached: %#v", doc.Metadata.Attachments)
				}
				attached, err := os.ReadFile(filepath.Join(filepath.Dir(doc.Path), filepath.FromSlash(doc.Metadata.Attachments[0])))
				if err != nil || !strings.Contains(string(attached), "Edited compiler source material.") {
					t.Fatalf("attachment does not hold the current payload: %q %v", attached, err)
				}
			} else if len(doc.Metadata.Attachments) != 0 {
				t.Fatalf("note without payload produced attachments: %#v", doc.Metadata.Attachments)
			}
			if err := os.Remove(indexstore.DBPath(cfg)); err != nil {
				t.Fatal(err)
			}
			if _, err := indexstore.Rebuild(cfg); err != nil {
				t.Fatal(err)
			}
			after, err := indexstore.Search(cfg, "compiler frontends backends", indexstore.SearchOptions{Limit: 8})
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("query changed after Inbox clean and index rebuild\nbefore=%#v\nafter=%#v\nerr=%v", before, after, err)
			}
		})
	}
}

func TestPersonalContentPackPublishesSixTypesAcrossFourDomains(t *testing.T) {
	root := filepath.Join(t.TempDir(), "personal-domains")
	initialized, err := vault.Init(vault.InitOptions{Path: root, Name: "personal-domains", Template: "personal"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := initialized.Config
	for _, name := range []string{"capture", "organize", "maintain", "query"} {
		if _, err := os.Stat(filepath.Join(root, "workflows", name+".md")); err != nil {
			t.Fatalf("initialized Vault omitted %s workflow: %v", name, err)
		}
	}
	type fixture struct {
		category string
		kind     string
		title    string
		keyword  string
		set      []string
	}
	fixtures := []fixture{
		{category: "development", kind: "plan", title: "Audit export plan", keyword: "auditexporttoken", set: []string{"plan_state=approved", "stakeholders=[auditor]"}},
		{category: "learning", kind: "note", title: "Compiler pipeline notes", keyword: "compilerlearningtoken", set: []string{"source_references=[book-chapter-1]"}},
		{category: "configuration", kind: "config", title: "Build cache configuration", keyword: "cacheconfigurationtoken", set: []string{"system=build-cache", "environment=local", "security_reference=secret-manager/path-only"}},
		{category: "business", kind: "rule", title: "Refund review rule", keyword: "refundruletoken", set: []string{"rule_state=active", "rule_owner=finance"}},
		{category: "business", kind: "guide", title: "Refund handling guide", keyword: "refundguidetoken", set: []string{"owner=operations"}},
		{category: "learning", kind: "review", title: "Compiler study review", keyword: "compilerreviewtoken", set: []string{"participants=[learner]"}},
	}
	work := t.TempDir()
	var drafts []string
	for i, item := range fixtures {
		added, err := inbox.Add(cfg, inbox.AddOptions{
			Input: "-", Name: item.kind + ".txt", Source: "e2e",
			Stdin: bytes.NewBufferString(item.keyword + " source material"), Now: time.Unix(int64(100+i), 0).UTC(),
		})
		if err != nil {
			t.Fatal(err)
		}
		draftPath := filepath.Join(work, item.kind+".md")
		set := append([]string{"category=" + item.category, "description=Representative " + item.category + " knowledge", "inbox_ids=[" + added[0].ID + "]"}, item.set...)
		if _, err := templates.CreateDraft(cfg, templates.CreateOptions{
			Kind: "knowledge", Name: item.kind, Title: item.title, Output: draftPath, Set: set,
			Now: time.Unix(150, 0).UTC(),
		}); err != nil {
			t.Fatal(err)
		}
		draftBytes, err := os.ReadFile(draftPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := document.Parse(draftBytes); err != nil {
			t.Fatal(err)
		}
		frontmatterEnd := bytes.Index(draftBytes[4:], []byte("\n---\n"))
		if frontmatterEnd < 0 {
			t.Fatalf("generated draft %s has no closing frontmatter delimiter", draftPath)
		}
		frontmatterEnd += 4 + len("\n---\n")
		finalBody := []byte("# " + item.title + "\n\n" + item.keyword + " is verified representative content with scope, evidence, boundaries, and validation.\n")
		finalDraft := append(append([]byte(nil), draftBytes[:frontmatterEnd]...), finalBody...)
		if err := os.WriteFile(draftPath, finalDraft, 0o600); err != nil {
			t.Fatal(err)
		}
		drafts = append(drafts, draftPath)
	}
	published, err := publish.Publish(cfg, publish.Options{Drafts: drafts, Now: time.Unix(300, 0).UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if len(published.ProcessedInbox) != len(fixtures) {
		t.Fatalf("not every source Inbox was processed: %#v", published.ProcessedInbox)
	}
	if _, err := indexstore.Rebuild(cfg); err != nil {
		t.Fatal(err)
	}
	for i, item := range fixtures {
		result := published.Items[i]
		if len(result.Warnings) != 0 {
			t.Fatalf("complete %s draft produced content-pack warnings: %v", item.kind, result.Warnings)
		}
		doc, err := document.FindByID(cfg.KnowledgeDir(), result.KnowledgeID)
		if err != nil {
			t.Fatal(err)
		}
		if doc.Metadata.Type != item.kind || doc.Metadata.Extra["category"] != item.category {
			t.Fatalf("published metadata lost orthogonal category/type: %#v", doc.Metadata)
		}
		found, err := indexstore.Search(cfg, item.keyword, indexstore.SearchOptions{Limit: 4})
		if err != nil || len(found.Candidates) == 0 || found.Candidates[0].KnowledgeID != result.KnowledgeID {
			t.Fatalf("query failed for %s/%s: %#v %v", item.category, item.kind, found, err)
		}
	}
}
