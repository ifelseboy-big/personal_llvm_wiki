package document

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testInboxID     = "inbox_01arz3ndektsv4rrffq69g5fav"
	testKnowledgeID = "know_01arz3ndektsv4rrffq69g5faw"
)

func TestMarkdownHashNormalizesLineEndingsOnly(t *testing.T) {
	a := HashBytes(NormalizeMarkdownBody([]byte("a\r\nb\r\n")))
	b := HashBytes(NormalizeMarkdownBody([]byte("a\nb\n")))
	if a != b {
		t.Fatalf("line ending normalization differs: %s != %s", a, b)
	}
	if a == HashBytes(NormalizeMarkdownBody([]byte("a\nb"))) {
		t.Fatal("final newline must remain hash-significant")
	}
}

func TestKnowledgeAttachmentMarkdownIsNotScannedAsDocument(t *testing.T) {
	root := t.TempDir()
	assetDir := filepath.Join(root, "note--"+testKnowledgeID+".assets", testInboxID)
	if err := os.MkdirAll(assetDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetDir, "source.md"), []byte("# raw source\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	docs, problems := ScanMarkdown(root)
	if len(docs) != 0 || len(problems) != 0 {
		t.Fatalf("attachment was scanned as Knowledge: docs=%d problems=%v", len(docs), problems)
	}
}

func TestSlugIsReadableAndBounded(t *testing.T) {
	got := Slug(" LLVM 的模块化架构 / IR ")
	if got != "llvm-的模块化架构-ir" {
		t.Fatalf("unexpected slug %q", got)
	}
	if len([]rune(Slug(strings.Repeat("x", 200)))) > 80 {
		t.Fatal("slug exceeded 80 runes")
	}
}

func TestKnowledgeRoundTripPreservesUnknownFields(t *testing.T) {
	body := []byte("# Stable fact\n\nSelf-contained fact.\n")
	meta := Metadata{
		ID: testKnowledgeID, Type: "note", Title: "Stable fact",
		PublishedAt: "2026-08-08T10:00:00Z", UpdatedAt: "2026-08-08T10:00:00Z",
		InboxIDs:    []string{testInboxID},
		Attachments: []string{"stable-fact--" + testKnowledgeID + ".assets/" + testInboxID + "/a.pdf"},
		Extra:       map[string]any{"description": "kept", "lifecycle": "current", "content_hash": "sha256:legacy"},
	}
	path := filepath.Join(t.TempDir(), "fact.md")
	if err := Write(path, meta, body); err != nil {
		t.Fatal(err)
	}
	doc, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Validate("knowledge"); err != nil {
		t.Fatal(err)
	}
	if doc.Metadata.Extra["content_hash"] != "sha256:legacy" || doc.Metadata.InboxIDs[0] != testInboxID || len(doc.Metadata.Attachments) != 1 {
		t.Fatalf("metadata was not preserved: %#v", doc.Metadata)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "schema_version") {
		t.Fatalf("knowledge frontmatter must not carry a format version:\n%s", data)
	}
}

func TestKnowledgeValidationOnlyRequiresIdentityTitleAndType(t *testing.T) {
	valid := Metadata{ID: testKnowledgeID, Type: "any-type", Title: "Edited by hand"}
	if err := (&Document{Metadata: valid, Body: []byte("no heading, no dates")}).Validate("knowledge"); err != nil {
		t.Fatalf("hand-edited knowledge was rejected: %v", err)
	}
	for name, meta := range map[string]Metadata{
		"missing title": {ID: testKnowledgeID, Type: "note"},
		"missing type":  {ID: testKnowledgeID, Title: "x"},
		"unsafe type":   {ID: testKnowledgeID, Type: "../note", Title: "x"},
		"inbox id":      {ID: testInboxID, Type: "note", Title: "x"},
	} {
		if err := (&Document{Metadata: meta}).Validate("knowledge"); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}

func TestInboxMetadataDoesNotFreezeEditableBody(t *testing.T) {
	meta := Metadata{ID: testInboxID, Title: "Note", Status: "pending", Source: "user",
		CapturedAt: time.Unix(0, 0).UTC().Format(time.RFC3339), MediaType: "text/plain", OriginalName: "note.txt",
		Extra: map[string]any{"custom": "preserved", "schema_version": 1, "payload_hash": "sha256:old"}}
	path := filepath.Join(t.TempDir(), "note.md")
	if err := Write(path, meta, []byte("original")); err != nil {
		t.Fatal(err)
	}
	doc, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	doc.Body = []byte("edited freely")
	if err := doc.Validate("inbox"); err != nil {
		t.Fatalf("body editing was rejected: %v", err)
	}
	data, err := Render(doc.Metadata, doc.Body)
	if err != nil {
		t.Fatal(err)
	}
	rendered, body, err := Parse(data)
	if err != nil || rendered.Extra["custom"] != "preserved" || rendered.Extra["payload_hash"] != "sha256:old" || string(body) != "edited freely" {
		t.Fatalf("render lost user properties or edits: %#v %v", rendered, err)
	}
}

func TestIDPrefixesRejectUndeclaredPrefixes(t *testing.T) {
	for prefix, id := range map[string]string{"inbox": testInboxID, "know": testKnowledgeID, "wiki": "wiki_01arz3ndektsv4rrffq69g5fax"} {
		if !ValidID(prefix, id) {
			t.Fatalf("valid %s id rejected", prefix)
		}
	}
	if ValidID("prm", "prm_01arz3ndektsv4rrffq69g5fav") || ValidID("op", "op_01arz3ndektsv4rrffq69g5fav") {
		t.Fatal("undeclared id prefixes were accepted")
	}
}

func TestFindByIDRejectsDuplicate(t *testing.T) {
	root := t.TempDir()
	body := []byte("# Duplicate\n")
	meta := Metadata{ID: testKnowledgeID, Type: "note", Title: "Duplicate"}
	for _, name := range []string{"a.md", "b.md"} {
		if err := Write(filepath.Join(root, name), meta, body); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := FindByID(root, testKnowledgeID); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate rejection, got %v", err)
	}
}
