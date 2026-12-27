package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"llm-wiki/internal/templates"
)

func TestCaptureOrganizePublishQueryWorkflow(t *testing.T) {
	root := filepath.Join(t.TempDir(), "wiki")
	runCLI(t, "", "init", root, "--name", "workflow", "--json", "--no-interactive")
	added := runCLI(t, "Stable IR decouples compiler components.", "inbox", "add", "-", "--name", "source.md", "--source", "user", "--wiki", root, "--json", "--no-interactive")
	inboxID := nestedString(t, added.Data, "items", 0, "id")
	if before := runCLI(t, "", "query", "Stable IR", "--wiki", root, "--json", "--no-interactive"); nestedFloat(t, before.Data, "count") != 0 {
		t.Fatalf("query returned Inbox content: %#v", before.Data)
	}
	// Ordinary edits and renames of Inbox material need no metadata maintenance.
	itemPath := filepath.Join(root, nestedString(t, added.Data, "items", 0, "item_path"))
	movedPath := filepath.Join(filepath.Dir(itemPath), "renamed.md")
	if err := os.Rename(itemPath, movedPath); err != nil {
		t.Fatal(err)
	}
	shownInbox := runCLI(t, "", "inbox", "show", inboxID, "--wiki", root, "--json", "--no-interactive")
	if nestedString(t, shownInbox.Data, "path") != relPath(t, root, movedPath) {
		t.Fatalf("moved Inbox note was not found: %#v", shownInbox.Data)
	}

	work := t.TempDir()
	draft := filepath.Join(work, "stable-ir.md")
	writeTestFile(t, draft, "---\ntype: note\ncategory: learning\ntitle: Stable IR\ndescription: Why LLVM keeps a stable IR\nlifecycle: current\naliases: [中间表示]\ninbox_ids: ["+inboxID+"]\n---\n# Stable IR\n\nStable IR decouples compiler components.\n")
	before := treeSnapshot(t, root)
	preview := runCLI(t, "", "publish", draft, "--dry-run", "--wiki", root, "--json", "--no-interactive")
	if !sameTree(before, treeSnapshot(t, root)) || len(preview.AffectedFiles) != 0 {
		t.Fatal("publish --dry-run wrote files")
	}
	if nestedString(t, preview.Data, "items", 0, "operation") != "create" || !strings.Contains(nestedString(t, preview.Data, "items", 0, "content"), "Stable IR decouples") {
		t.Fatalf("preview omitted the content to confirm: %#v", preview.Data)
	}
	published := runCLI(t, "", "publish", draft, "--wiki", root, "--json", "--no-interactive")
	knowledgeID := nestedString(t, published.Data, "items", 0, "knowledge_id")
	knowledgePath := nestedString(t, published.Data, "items", 0, "path")
	if nestedFloat(t, published.Data.(map[string]any)["index"], "documents") != 1 || len(published.Warnings) != 0 {
		t.Fatalf("publish did not update the index cleanly: %#v", published)
	}
	if processed := runCLI(t, "", "inbox", "list", "--status", "processed", "--wiki", root, "--json", "--no-interactive"); nestedFloat(t, processed.Data, "count") != 1 {
		t.Fatalf("source Inbox was not marked processed: %#v", processed.Data)
	}

	for _, question := range []string{"Stable IR", "中间表示"} {
		query := runCLI(t, "", "query", question, "--wiki", root, "--json", "--no-interactive")
		if nestedFloat(t, query.Data, "count") < 1 || nestedString(t, query.Data, "evidence", 0, "knowledge_id") != knowledgeID ||
			nestedString(t, query.Data, "evidence", 0, "lifecycle", "value") != "current" {
			t.Fatalf("query %q missed published knowledge: %#v", question, query.Data)
		}
	}
	listed := runCLI(t, "", "list", "--wiki", root, "--json", "--no-interactive")
	if nestedFloat(t, listed.Data, "count") != 1 || nestedString(t, listed.Data, "items", 0, "properties", "description") != "Why LLVM keeps a stable IR" {
		t.Fatalf("list is not a usable catalog: %#v", listed.Data)
	}
	shown := runCLI(t, "", "show", knowledgeID, "--wiki", root, "--json", "--no-interactive")
	if nestedString(t, shown.Data, "path") != knowledgePath || !strings.Contains(nestedString(t, shown.Data, "body"), "decouples") {
		t.Fatalf("show did not return the Markdown: %#v", shown.Data)
	}

	// A human edit is picked up by the next query without any index command.
	absolute := filepath.Join(root, filepath.FromSlash(knowledgePath))
	data, err := os.ReadFile(absolute)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, absolute, strings.Replace(string(data), "decouples compiler components.", "decouples compiler components. HandEditNeedle", 1))
	bumpMtime(t, absolute)
	if query := runCLI(t, "", "query", "HandEditNeedle", "--wiki", root, "--json", "--no-interactive"); nestedFloat(t, query.Data, "count") != 1 {
		t.Fatalf("hand edit was not visible to query: %#v", query.Data)
	}

	update := filepath.Join(work, "update.md")
	writeTestFile(t, update, strings.Replace(string(data), "decouples compiler components.", "decouples front ends from back ends.", 1))
	updatePreview := runCLI(t, "", "publish", update, "--dry-run", "--wiki", root, "--json", "--no-interactive")
	if diff := nestedString(t, updatePreview.Data, "items", 0, "diff"); !strings.Contains(diff, "+Stable IR decouples front ends from back ends.") {
		t.Fatalf("update preview omitted the diff: %s", diff)
	}
	updated := runCLI(t, "", "publish", update, "--wiki", root, "--json", "--no-interactive")
	history := nestedString(t, updated.Data, "items", 0, "history")
	if previous, err := os.ReadFile(filepath.Join(root, history)); err != nil || !strings.Contains(string(previous), "HandEditNeedle") {
		t.Fatalf("history does not keep the hand-edited version: %v", err)
	}

	runCLI(t, "", "inbox", "clean", "--processed", "--yes", "--wiki", root, "--json", "--no-interactive")
	if _, err := os.Stat(absolute); err != nil {
		t.Fatalf("cleaning Inbox affected knowledge: %v", err)
	}
	doctor := runCLI(t, "", "doctor", "--wiki", root, "--json", "--no-interactive")
	if healthy, _ := doctor.Data.(map[string]any)["healthy"].(bool); !healthy {
		t.Fatalf("doctor is unhealthy after a normal workflow: %#v", doctor.Data)
	}
}

func TestPublishRejectionIsStableAndWritesNothing(t *testing.T) {
	root := filepath.Join(t.TempDir(), "wiki")
	runCLI(t, "", "init", root, "--json", "--no-interactive")
	draft := filepath.Join(t.TempDir(), "draft.md")
	writeTestFile(t, draft, "---\ntitle: No type\n---\n# No type\n")
	before := treeSnapshot(t, root)
	failed := runCLIFailure(t, "", "publish", draft, "--wiki", root, "--json", "--no-interactive")
	if failed.Error == nil || failed.Error.Code != "PUBLISH_DRAFT_INVALID" {
		t.Fatalf("unexpected rejection: %#v", failed)
	}
	if !sameTree(before, treeSnapshot(t, root)) {
		t.Fatal("rejected publish wrote files")
	}
}

func TestIndexFailureAfterPublishIsOnlyAWarning(t *testing.T) {
	root := filepath.Join(t.TempDir(), "wiki")
	runCLI(t, "", "init", root, "--json", "--no-interactive")
	draft := filepath.Join(t.TempDir(), "draft.md")
	writeTestFile(t, draft, "---\ntype: note\ncategory: learning\ntitle: Recoverable\ndescription: Complete knowledge\nlifecycle: current\n---\n# Recoverable\n\nRecoverableNeedle.\n")
	indexPath := filepath.Join(root, ".llm-wiki", "index.sqlite")
	if err := os.Remove(indexPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(indexPath, 0o700); err != nil {
		t.Fatal(err)
	}
	published := runCLI(t, "", "publish", draft, "--wiki", root, "--json", "--no-interactive")
	if len(published.Warnings) != 1 || !strings.Contains(published.Warnings[0], "index was not updated") {
		t.Fatalf("index failure was not reported as a warning: %#v", published)
	}
	if _, err := os.Stat(filepath.Join(root, nestedString(t, published.Data, "items", 0, "path"))); err != nil {
		t.Fatalf("knowledge was not written: %v", err)
	}
	if err := os.Remove(indexPath); err != nil {
		t.Fatal(err)
	}
	if query := runCLI(t, "", "query", "RecoverableNeedle", "--wiki", root, "--json", "--no-interactive"); nestedFloat(t, query.Data, "count") != 1 {
		t.Fatalf("query did not rebuild the missing index: %#v", query.Data)
	}
}

func TestDoctorSeparatesErrorsFromWarnings(t *testing.T) {
	root := filepath.Join(t.TempDir(), "wiki")
	runCLI(t, "", "init", root, "--json", "--no-interactive")
	loose := filepath.Join(root, "knowledge", "loose.md")
	writeTestFile(t, loose, "---\nid: know_01arz3ndektsv4rrffq69g5faw\ntype: scratch\ntitle: Loose\n---\nNo heading, no category.\n")
	doctor := runCLI(t, "", "doctor", "--wiki", root, "--json", "--no-interactive")
	if len(doctor.Warnings) == 0 || !strings.Contains(strings.Join(doctor.Warnings, "\n"), "knowledge/loose.md") {
		t.Fatalf("content-pack problems were not reported as warnings: %#v", doctor)
	}
	writeTestFile(t, filepath.Join(root, "knowledge", "broken.md"), "---\ntitle: [unterminated\n---\n")
	failed := runCLIFailure(t, "", "doctor", "--wiki", root, "--json", "--no-interactive")
	if failed.Error == nil || failed.Error.Code != "DOCTOR_CHECK_FAILED" {
		t.Fatalf("unreadable knowledge did not fail doctor: %#v", failed)
	}
	// Reading keeps working for every other document.
	if query := runCLI(t, "", "query", "Loose", "--wiki", root, "--json", "--no-interactive"); nestedFloat(t, query.Data, "count") != 1 || len(query.Warnings) != 1 {
		t.Fatalf("one broken file blocked reading: %#v", query)
	}
}

func TestContentPackVersionDifferenceIsAWarning(t *testing.T) {
	root := filepath.Join(t.TempDir(), "wiki")
	runCLI(t, "", "init", root, "--json", "--no-interactive")
	configPath := filepath.Join(root, "llm-wiki.toml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := templates.LoadManifest("personal")
	if err != nil {
		t.Fatal(err)
	}
	older := strings.NewReplacer("'"+manifest.Version+"'", "'0.0.1'", `"`+manifest.Version+`"`, `"0.0.1"`).Replace(string(data))
	if older == string(data) {
		t.Fatal("template version not found in llm-wiki.toml")
	}
	writeTestFile(t, configPath, older)
	status := runCLI(t, "", "status", "--wiki", root, "--json", "--no-interactive")
	if !strings.Contains(strings.Join(status.Warnings, "\n"), "template upgrade") {
		t.Fatalf("version difference was not reported: %#v", status.Warnings)
	}
	runCLI(t, "", "query", "anything", "--wiki", root, "--json", "--no-interactive")
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func bumpMtime(t *testing.T, path string) {
	t.Helper()
	later := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

func relPath(t *testing.T, root, path string) string {
	t.Helper()
	rel, err := filepath.Rel(root, path)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(rel)
}

func treeSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := relPath(t, root, path)
		if entry.IsDir() || strings.HasPrefix(rel, ".llm-wiki/locks/") {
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

func sameTree(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}
	return true
}

func runCLI(t *testing.T, stdin string, args ...string) Response {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := NewRootCommandWithIO(bytes.NewBufferString(stdin), &stdout, &stderr)
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("command %v failed: %v stderr=%s stdout=%s", args, err, stderr.String(), stdout.String())
	}
	var response Response
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("decode response for %v: %v output=%s", args, err, stdout.String())
	}
	if !response.OK {
		t.Fatalf("command %v returned failure: %#v", args, response)
	}
	return response
}

func runCLIFailure(t *testing.T, stdin string, args ...string) Response {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := NewRootCommandWithIO(bytes.NewBufferString(stdin), &stdout, &stderr)
	cmd.SetArgs(args)
	if err := cmd.Execute(); err == nil {
		t.Fatalf("command %v unexpectedly succeeded: %s", args, stdout.String())
	} else {
		RenderFailure(cmd, err)
	}
	var response Response
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("decode failure response for %v: %v output=%s", args, err, stdout.String())
	}
	return response
}

func nestedString(t *testing.T, value any, path ...any) string {
	t.Helper()
	current := value
	for _, part := range path {
		switch key := part.(type) {
		case string:
			object, ok := current.(map[string]any)
			if !ok {
				t.Fatalf("%v is not an object at %q", current, key)
			}
			current = object[key]
		case int:
			list, ok := current.([]any)
			if !ok || key >= len(list) {
				t.Fatalf("%v is not a list containing %d", current, key)
			}
			current = list[key]
		}
	}
	result, ok := current.(string)
	if !ok {
		t.Fatalf("%v is not a string", current)
	}
	return result
}

func nestedFloat(t *testing.T, value any, key string) float64 {
	t.Helper()
	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("%v is not an object", value)
	}
	result, ok := object[key].(float64)
	if !ok {
		t.Fatalf("%v is not numeric", object[key])
	}
	return result
}

func TestSelfContainedInboxJSONSnapshotAndPendingCleanup(t *testing.T) {
	root := filepath.Join(t.TempDir(), "wiki")
	runCLI(t, "", "init", root, "--json", "--no-interactive")
	added := runCLI(t, "raw text", "inbox", "add", "-", "--name", "raw.txt", "--title", "登录功能", "--summary", "登录流程的原始记录", "--wiki", root, "--json", "--no-interactive")
	id := nestedString(t, added.Data, "items", 0, "id")
	if len(added.AffectedFiles) != 2 {
		t.Fatalf("text capture omitted the topic index: %#v", added)
	}
	itemPath := nestedString(t, added.Data, "items", 0, "item_path")
	indexPath := filepath.Join(filepath.Dir(filepath.Dir(itemPath)), "index.md")
	index, err := os.ReadFile(filepath.Join(root, indexPath))
	if err != nil || !bytes.Contains(index, []byte("登录流程的原始记录")) || !strings.Contains(strings.Join(added.AffectedFiles, "\n"), filepath.ToSlash(indexPath)) {
		t.Fatalf("CLI did not return the topic index: %s %#v %v", index, added.AffectedFiles, err)
	}
	shown := runCLI(t, "", "inbox", "show", id, "--wiki", root, "--json", "--no-interactive")
	path := nestedString(t, shown.Data, "path")
	metadata, _ := shown.Data.(map[string]any)["metadata"].(map[string]any)
	if _, hasVersion := metadata["schema_version"]; path != nestedString(t, shown.Data, "payload_path") || hasVersion || nestedString(t, shown.Data, "body") != "raw text" {
		t.Fatalf("bad Inbox show protocol: %#v", shown.Data)
	}
	before, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	runCLI(t, "", "inbox", "list", "--wiki", root, "--json", "--no-interactive")
	after, err := os.ReadFile(filepath.Join(root, path))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("reading persisted a snapshot hash")
	}
	runCLI(t, "", "inbox", "clean", id, "--yes", "--wiki", root, "--json", "--no-interactive")
	if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
		t.Fatalf("pending note was not deleted: %v", err)
	}
}

func TestBatchInboxJSONReportsSharedTopicIndexOnce(t *testing.T) {
	root := filepath.Join(t.TempDir(), "wiki")
	runCLI(t, "", "init", root, "--json", "--no-interactive")
	base := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(base, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	manifest := filepath.Join(base, "batch.json")
	if err := os.WriteFile(manifest, []byte(`{"schema_version":1,"items":[{"input":"a.txt","title":"同一主题"},{"input":"b.txt","title":"同一主题"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	added := runCLI(t, "", "inbox", "add", "--batch-manifest", manifest, "--wiki", root, "--json", "--no-interactive")
	if len(added.AffectedFiles) != 3 {
		t.Fatalf("batch must report two notes and one index: %#v", added.AffectedFiles)
	}
	indexes := 0
	for _, path := range added.AffectedFiles {
		if strings.HasSuffix(path, "/index.md") {
			indexes++
		}
	}
	if indexes != 1 {
		t.Fatalf("batch reported duplicate topic indexes: %#v", added.AffectedFiles)
	}
}
