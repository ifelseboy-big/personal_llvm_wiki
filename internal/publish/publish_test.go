package publish

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"llm-wiki/internal/config"
	"llm-wiki/internal/document"
	"llm-wiki/internal/inbox"
	"llm-wiki/internal/vault"
)

var publishNow = time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

const validDraft = `---
type: note
title: Stable IR
category: learning
description: Why LLVM uses a stable IR
lifecycle: current
aliases: [LLVM IR]
---

# Stable IR

The IR decouples front ends from back ends.
`

func TestCreatePreviewWritesNothingThenPublishes(t *testing.T) {
	cfg := publishWiki(t)
	added := addInbox(t, cfg, "source.bin", []byte{0, 1, 2})
	draft := writeDraft(t, strings.Replace(validDraft, "aliases: [LLVM IR]", "aliases: [LLVM IR]\ninbox_ids: ["+added.ID+"]", 1))

	before := snapshot(t, cfg.Root)
	preview, err := Publish(cfg, Options{Drafts: []string{draft}, DryRun: true, Now: publishNow})
	if err != nil {
		t.Fatal(err)
	}
	if after := snapshot(t, cfg.Root); !equalSnapshots(before, after) {
		t.Fatal("dry-run wrote files")
	}
	item := preview.Items[0]
	if item.Operation != "create" || item.Written || !document.ValidID("know", item.KnowledgeID) ||
		!strings.HasPrefix(item.Path, "knowledge/note/stable-ir--know_") || !strings.Contains(item.Content, "The IR decouples") ||
		len(item.Attachments) != 1 || len(item.Warnings) != 0 {
		t.Fatalf("unexpected preview: %#v", item)
	}

	result, err := Publish(cfg, Options{Drafts: []string{draft}, Now: publishNow})
	if err != nil {
		t.Fatal(err)
	}
	item = result.Items[0]
	if !item.Written || item.Content != "" || item.History != "" {
		t.Fatalf("unexpected result: %#v", item)
	}
	doc, err := document.Read(filepath.Join(cfg.Root, item.Path))
	if err != nil {
		t.Fatal(err)
	}
	stamp := publishNow.Format(time.RFC3339)
	if doc.Metadata.ID != item.KnowledgeID || doc.Metadata.PublishedAt != stamp || doc.Metadata.UpdatedAt != stamp ||
		len(doc.Metadata.InboxIDs) != 1 || len(doc.Metadata.Attachments) != 1 || doc.Metadata.Aliases[0] != "LLVM IR" {
		t.Fatalf("published metadata is wrong: %#v", doc.Metadata)
	}
	asset, err := os.ReadFile(filepath.Join(filepath.Dir(doc.Path), filepath.FromSlash(doc.Metadata.Attachments[0])))
	if err != nil || !bytes.Equal(asset, []byte{0, 1, 2}) {
		t.Fatalf("attachment was not copied: %v %v", asset, err)
	}
	source, err := inbox.Show(cfg, added.ID)
	if err != nil || source.Metadata.Status != "processed" || source.Metadata.KnowledgeIDs[0] != item.KnowledgeID {
		t.Fatalf("inbox was not marked processed: %#v %v", source, err)
	}
	if len(result.ProcessedInbox) != 1 {
		t.Fatalf("processed inbox paths missing: %#v", result)
	}
}

func TestUpdateKeepsPathAndHistoryAndMergesSources(t *testing.T) {
	cfg := publishWiki(t)
	first := addInbox(t, cfg, "first.txt", []byte("first source"))
	created, err := Publish(cfg, Options{Drafts: []string{writeDraft(t, strings.Replace(validDraft, "aliases: [LLVM IR]", "inbox_ids: ["+first.ID+"]", 1))}, Now: publishNow})
	if err != nil {
		t.Fatal(err)
	}
	id, path := created.Items[0].KnowledgeID, filepath.Join(cfg.Root, created.Items[0].Path)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// A NUL byte keeps the input binary on every platform's MIME table.
	second := addInbox(t, cfg, "second.bin", []byte{0, 9})
	updated := strings.Replace(validDraft, "type: note", "id: "+id+"\ntype: note\ninbox_ids: ["+second.ID+"]", 1)
	updated = strings.Replace(updated, "The IR decouples front ends from back ends.", "The IR decouples front ends, optimizers, and back ends.", 1)
	draft := writeDraft(t, updated)
	later := publishNow.Add(time.Hour)
	preview, err := Publish(cfg, Options{Drafts: []string{draft}, DryRun: true, Now: later})
	if err != nil {
		t.Fatal(err)
	}
	diff := preview.Items[0].Diff
	if preview.Items[0].Operation != "update" || !strings.Contains(diff, "-The IR decouples front ends from back ends.") ||
		!strings.Contains(diff, "+The IR decouples front ends, optimizers, and back ends.") || strings.Contains(diff, "-# Stable IR") {
		t.Fatalf("update preview is not a focused diff:\n%s", diff)
	}
	result, err := Publish(cfg, Options{Drafts: []string{draft}, Now: later})
	if err != nil {
		t.Fatal(err)
	}
	item := result.Items[0]
	if filepath.Join(cfg.Root, item.Path) != path || item.History != ".llm-wiki/history/"+id+"/20261227T110000Z.md" {
		t.Fatalf("update moved the file or skipped history: %#v", item)
	}
	history, err := os.ReadFile(filepath.Join(cfg.Root, item.History))
	if err != nil || !bytes.Equal(history, original) {
		t.Fatalf("history does not hold the previous version: %v", err)
	}
	doc, err := document.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Metadata.PublishedAt != publishNow.Format(time.RFC3339) || doc.Metadata.UpdatedAt != later.Format(time.RFC3339) ||
		len(doc.Metadata.InboxIDs) != 2 || len(doc.Metadata.Attachments) != 1 || !strings.Contains(string(doc.Body), "optimizers") {
		t.Fatalf("update metadata is wrong: %#v", doc.Metadata)
	}

	// A second update in the same second keeps both history versions.
	if result, err := Publish(cfg, Options{Drafts: []string{draft}, Now: later}); err != nil || !strings.HasSuffix(result.Items[0].History, "-1.md") {
		t.Fatalf("history collision overwrote a version: %#v %v", result, err)
	}
}

func TestHandEditedKnowledgeCanBeUpdated(t *testing.T) {
	cfg := publishWiki(t)
	id := "know_01arz3ndektsv4rrffq69g5faw"
	moved := filepath.Join(cfg.KnowledgeDir(), "my-own-name.md")
	if err := os.WriteFile(moved, []byte("---\nid: "+id+"\ntype: note\ntitle: Hand written\n---\nNo heading.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	draft := writeDraft(t, "---\nid: "+id+"\n---\n# Hand written\n\nNow with a heading.\n")
	result, err := Publish(cfg, Options{Drafts: []string{draft}, Now: publishNow})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := document.Read(moved)
	if err != nil || result.Items[0].Path != "knowledge/my-own-name.md" || doc.Metadata.Title != "Hand written" || doc.Metadata.Type != "note" {
		t.Fatalf("hand-edited knowledge was not updated in place: %#v %#v %v", result.Items[0], doc, err)
	}
}

func TestContentPackProblemsAreWarningsNotErrors(t *testing.T) {
	cfg := publishWiki(t)
	draft := writeDraft(t, "---\ntype: scratch\ntitle: Loose note\ncategory: unknown\nrelated: [know_01arz3ndektsv4rrffq69g5faw]\n---\n# Different heading\n\n{{todo}}\n")
	result, err := Publish(cfg, Options{Drafts: []string{draft}, Now: publishNow})
	if err != nil {
		t.Fatalf("content-pack problems blocked publishing: %v", err)
	}
	warnings := strings.Join(result.Items[0].Warnings, "\n")
	for _, expected := range []string{"type \"scratch\"", "category", "description", "H1", "template variables", "does not exist"} {
		if !strings.Contains(warnings, expected) {
			t.Fatalf("warnings omit %q:\n%s", expected, warnings)
		}
	}
	if _, err := os.Stat(filepath.Join(cfg.Root, result.Items[0].Path)); err != nil {
		t.Fatalf("knowledge with warnings was not written: %v", err)
	}
}

func TestRejectedDraftsWriteNothing(t *testing.T) {
	cfg := publishWiki(t)
	good := writeDraft(t, validDraft)
	cases := map[string][]string{
		"missing type":         {good, writeDraft(t, "---\ntitle: No type\n---\n# No type\n")},
		"missing title":        {writeDraft(t, "---\ntype: note\n---\nNo title anywhere.\n")},
		"unsafe type":          {writeDraft(t, "---\ntype: ../escape\ntitle: Escape\n---\n")},
		"no frontmatter":       {writeDraft(t, "# Plain markdown\n")},
		"broken frontmatter":   {writeDraft(t, "---\ntitle: [unterminated\n---\n")},
		"unknown id":           {writeDraft(t, "---\nid: know_01arz3ndektsv4rrffq69g5faw\ntype: note\ntitle: Missing\n---\n")},
		"invalid id":           {writeDraft(t, "---\nid: inbox_01arz3ndektsv4rrffq69g5faw\ntype: note\ntitle: Wrong\n---\n")},
		"unknown inbox":        {writeDraft(t, "---\ntype: note\ntitle: Source\ninbox_ids: [inbox_01arz3ndektsv4rrffq69g5faw]\n---\n")},
		"duplicate draft path": {good, good},
		"draft in knowledge":   {writeFile(t, filepath.Join(cfg.KnowledgeDir(), "draft.md"), validDraft)},
		"draft in runtime":     {writeFile(t, filepath.Join(cfg.RuntimeDir(), "draft.md"), validDraft)},
	}
	for name, drafts := range cases {
		t.Run(name, func(t *testing.T) {
			before := snapshot(t, cfg.Root)
			if _, err := Publish(cfg, Options{Drafts: drafts, Now: publishNow}); !errors.Is(err, ErrInvalidDraft) {
				t.Fatalf("expected ErrInvalidDraft, got %v", err)
			}
			if after := snapshot(t, cfg.Root); !equalSnapshots(before, after) {
				t.Fatal("rejected publish wrote files")
			}
		})
	}
}

func TestTwoDraftsCannotTargetTheSameKnowledge(t *testing.T) {
	cfg := publishWiki(t)
	created, err := Publish(cfg, Options{Drafts: []string{writeDraft(t, validDraft)}, Now: publishNow})
	if err != nil {
		t.Fatal(err)
	}
	update := "---\nid: " + created.Items[0].KnowledgeID + "\n---\n# Stable IR\n"
	before := snapshot(t, cfg.Root)
	if _, err := Publish(cfg, Options{Drafts: []string{writeDraft(t, update), writeDraft(t, update)}, Now: publishNow}); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("two drafts for one id were accepted: %v", err)
	}
	if !equalSnapshots(before, snapshot(t, cfg.Root)) {
		t.Fatal("rejected publish wrote files")
	}
}

func TestPublishRequiresTheWriteLock(t *testing.T) {
	cfg := publishWiki(t)
	lock, err := vault.AcquireWrite(cfg, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	before := snapshot(t, cfg.Root)
	if _, err := Publish(cfg, Options{Drafts: []string{writeDraft(t, validDraft)}, Now: publishNow}); !errors.Is(err, vault.ErrLocked) {
		t.Fatalf("publish ignored the write lock: %v", err)
	}
	if !equalSnapshots(before, snapshot(t, cfg.Root)) {
		t.Fatal("locked publish wrote files")
	}
}

func TestUnifiedDiffShowsOnlyChangedHunks(t *testing.T) {
	var old, updated []string
	for i := 1; i <= 30; i++ {
		line := "line " + string(rune('a'+i%26))
		old = append(old, line)
		updated = append(updated, line)
	}
	updated[2] = "changed early"
	updated[25] = "changed late"
	diff := unifiedDiff("knowledge/x.md", []byte(strings.Join(old, "\n")+"\n"), []byte(strings.Join(updated, "\n")+"\n"))
	if strings.Count(diff, "@@ -") != 2 || !strings.Contains(diff, "+changed early") || !strings.Contains(diff, "+changed late") ||
		strings.Count(diff, "\n ") > 12 {
		t.Fatalf("diff is not hunk-based:\n%s", diff)
	}
	if unifiedDiff("x", []byte("same\n"), []byte("same\n")) != "" {
		t.Fatal("identical files produced a diff")
	}
}

func publishWiki(t *testing.T) *config.Instance {
	t.Helper()
	result, err := vault.Init(vault.InitOptions{Path: filepath.Join(t.TempDir(), "wiki"), Name: "publish-test", Template: "personal"})
	if err != nil {
		t.Fatal(err)
	}
	return result.Config
}

func addInbox(t *testing.T, cfg *config.Instance, name string, data []byte) inbox.Added {
	t.Helper()
	added, err := inbox.Add(cfg, inbox.AddOptions{Input: "-", Name: name, Stdin: bytes.NewReader(data), Now: publishNow})
	if err != nil {
		t.Fatal(err)
	}
	return added[0]
}

func writeDraft(t *testing.T, content string) string {
	t.Helper()
	dir, err := os.MkdirTemp(t.TempDir(), "draft")
	if err != nil {
		t.Fatal(err)
	}
	return writeFile(t, filepath.Join(dir, "draft.md"), content)
}

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// snapshot records every file under root except the lock file, which a real
// run creates even when it writes nothing else.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if entry.IsDir() || strings.HasPrefix(filepath.ToSlash(rel), ".llm-wiki/locks/") {
			return nil
		}
		data, err := os.ReadFile(path)
		files[rel] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func equalSnapshots(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if other, ok := b[key]; !ok || other != value {
			return false
		}
	}
	return true
}
