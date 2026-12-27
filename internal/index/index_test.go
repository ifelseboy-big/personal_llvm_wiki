package index

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"llm-wiki/internal/config"
	"llm-wiki/internal/document"
	"llm-wiki/internal/governance"
	"llm-wiki/internal/inbox"
	"llm-wiki/internal/sqlite3simple"
	"llm-wiki/internal/vault"
)

func search(t *testing.T, cfg *config.Instance, query string) *SearchResult {
	t.Helper()
	result, err := Search(cfg, query, SearchOptions{Limit: 8})
	if err != nil {
		t.Fatalf("search %q: %v", query, err)
	}
	return result
}

func hits(result *SearchResult, id string) bool {
	for _, candidate := range result.Candidates {
		if candidate.KnowledgeID == id {
			return true
		}
	}
	return false
}

func TestIndexContainsOnlyKnowledge(t *testing.T) {
	cfg := indexWiki(t)
	if _, err := inbox.Add(cfg, inbox.AddOptions{Input: "-", Name: "private.txt", Stdin: bytes.NewBufferString("InboxOnlyNeedleZXQ"), Now: time.Unix(100, 0).UTC()}); err != nil {
		t.Fatal(err)
	}
	result, err := Rebuild(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if result.Documents != 0 || !result.FullRebuild {
		t.Fatalf("index exposed non-knowledge material: %#v", result)
	}
	db, err := sql.Open(sqlite3simple.DriverName, DBPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM documents`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("inbox leaked into documents: %d %v", count, err)
	}
	if found := search(t, cfg, "InboxOnlyNeedleZXQ"); len(found.Candidates) != 0 {
		t.Fatalf("inbox leaked into FTS: %#v", found)
	}
}

func TestMetadataChangesForceRebuild(t *testing.T) {
	for _, key := range []string{"schema_version", "tokenizer_version", "chunking", "wiki_id"} {
		t.Run(key, func(t *testing.T) {
			cfg := indexWiki(t)
			id := writeKnowledge(t, cfg, 1, "Rebuild trigger", "# Rebuild trigger\n\nRebuildNeedle.\n")
			if _, err := Rebuild(cfg); err != nil {
				t.Fatal(err)
			}
			db, err := openDB(DBPath(cfg))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE meta SET value='tampered' WHERE key=?`, key); err != nil {
				db.Close()
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			updated, err := Update(cfg, false)
			if err != nil || !updated.FullRebuild {
				t.Fatalf("metadata change did not force rebuild: %#v %v", updated, err)
			}
			status, err := GetStatus(cfg)
			if err != nil || status.SchemaVersion != SchemaVersion || status.Documents != 1 {
				t.Fatalf("rebuilt index is not current: %#v %v", status, err)
			}
			if !hits(search(t, cfg, "RebuildNeedle"), id) {
				t.Fatal("rebuilt index lost the document")
			}
		})
	}
}

func TestContentPackChangeForcesRebuild(t *testing.T) {
	cfg := indexWiki(t)
	writeKnowledge(t, cfg, 1, "Policy drift", "# Policy drift\n\nPolicyHashNeedle remains searchable.\n")
	if _, err := Rebuild(cfg); err != nil {
		t.Fatal(err)
	}
	policy, err := governance.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	policy.Categories = append(policy.Categories, governance.NamedDefinition{Name: "test-added-domain", Description: "Added only by test data"})
	data, err := json.MarshalIndent(policy, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.ContentPackPath(), append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	updated, err := Update(cfg, false)
	if err != nil || !updated.FullRebuild {
		t.Fatalf("content pack change did not force rebuild: %#v %v", updated, err)
	}
}

func TestQueryNormalizationAndRelaxedBigrams(t *testing.T) {
	normalized := normalizeQuery("请问：LLVM 的核心结论是什么？")
	if normalized != "llvm 核心结论" {
		t.Fatalf("unexpected normalized query %q", normalized)
	}
	if got := relaxedQuery(normalized); got != `"llvm" OR "核心" OR "心结" OR "结论"` {
		t.Fatalf("unexpected relaxed query %q", got)
	}
	for _, query := range []string{"的", "是什么", "请问，是否？", strings.Repeat("，。！？", 5)} {
		if got := normalizeQuery(query); got != "" {
			t.Fatalf("wrapper-only query %q normalized to %q", query, got)
		}
	}
}

func TestMakeChunksInheritsHeading(t *testing.T) {
	body := []byte("# Inherited heading\n\nfirst line fills the first chunk\nsecond line starts later\nthird line remains under the heading\n")
	chunks := makeChunks("know_01arz3ndektsv4rrffq69g5faw", body, 48, 0)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %#v", chunks)
	}
	for i, chunk := range chunks {
		if chunk.HeadingPath != "Inherited heading" {
			t.Fatalf("chunk %d lost inherited heading: %#v", i, chunk)
		}
	}
}

func TestSearchRanksStablyAndReturnsMetadata(t *testing.T) {
	cfg := indexWiki(t)
	first := writeKnowledge(t, cfg, 1, "LLVM stable IR", "# LLVM stable IR\n\nStableNeedleZXQ enables decoupled compiler components.\n")
	writeKnowledge(t, cfg, 2, "Other", "# Other\n\nUnrelated content.\n")
	if _, err := Rebuild(cfg); err != nil {
		t.Fatal(err)
	}
	one := search(t, cfg, "StableNeedleZXQ")
	if len(one.Candidates) == 0 || one.Candidates[0].KnowledgeID != first {
		t.Fatalf("expected knowledge hit: %#v", one)
	}
	top := one.Candidates[0]
	if top.Title != "LLVM stable IR" || top.Type != "note" || !strings.Contains(top.Body, "StableNeedleZXQ") ||
		top.Metadata.Extra["category"] != "learning" || top.StartLine < 1 || top.EndLine < top.StartLine {
		t.Fatalf("candidate is missing evidence or metadata: %#v", top)
	}
	two := search(t, cfg, "StableNeedleZXQ")
	if fmt.Sprint(one.Candidates) != fmt.Sprint(two.Candidates) {
		t.Fatalf("ranking is unstable: %#v %#v", one, two)
	}
}

func TestChineseRankingFallbackAndLifecycleFilter(t *testing.T) {
	cfg := indexWiki(t)
	cfg.Index.ChunkMaxChars = 256
	cfg.Index.ChunkOverlapChars = 0
	base := time.Date(2026, 8, 9, 8, 0, 0, 0, time.UTC)
	llvmID := writeEvaluationKnowledge(t, cfg, base.Add(time.Millisecond), "LLVM 核心结论", "LLVM 使用稳定 IR 连接前端、优化器和后端，实现组件解耦。", []string{"编译器架构"}, []string{"模块化编译框架"})
	meetingID := writeEvaluationKnowledge(t, cfg, base.Add(2*time.Millisecond), "团队会议记录", "核心结论用于记录下周的会议室安排，与编译器无关。", nil, nil)
	titleID := writeEvaluationKnowledge(t, cfg, base.Add(3*time.Millisecond), "TitlePriorityZXQ", "普通正文。", nil, nil)
	writeEvaluationKnowledge(t, cfg, base.Add(4*time.Millisecond), "正文命中文档", "TitlePriorityZXQ 只在正文出现。"+strings.Repeat("填充内容用于降低正文密度。", 20), nil, nil)
	strictID := writeEvaluationKnowledge(t, cfg, base.Add(5*time.Millisecond), "火星协议说明", "完整严格命中。", nil, nil)
	writeEvaluationKnowledge(t, cfg, base.Add(6*time.Millisecond), "火星观测", "只有连续二字片段。", nil, nil)
	writeEvaluationKnowledge(t, cfg, base.Add(7*time.Millisecond), "网络协议", "只有另一个连续二字片段。", nil, nil)
	if _, err := Rebuild(cfg); err != nil {
		t.Fatal(err)
	}
	if err := ProbeTokenizer(cfg); err != nil {
		t.Fatalf("simple tokenizer probe failed: %v", err)
	}
	for _, test := range []struct{ query, expected string }{
		{query: "LLVM 的核心结论", expected: llvmID}, {query: "稳定 IR", expected: llvmID},
		{query: "模块化编译框架", expected: llvmID}, {query: "TitlePriorityZXQ", expected: titleID},
	} {
		result := search(t, cfg, test.query)
		if len(result.Candidates) == 0 || result.Candidates[0].KnowledgeID != test.expected {
			t.Fatalf("query %q did not rank %s first: %#v", test.query, test.expected, result)
		}
	}
	fallback, err := Search(cfg, "火星协议", SearchOptions{Limit: 3})
	if err != nil || len(fallback.Candidates) != 3 || fallback.Candidates[0].KnowledgeID != strictID || fallback.Candidates[0].RetrievalMode != "strict" {
		t.Fatalf("strict result did not stay ahead of relaxed fallback: %#v %v", fallback, err)
	}
	if fmt.Sprint(fallback.RetrievalModes) != "[strict relaxed]" {
		t.Fatalf("unexpected retrieval modes: %#v", fallback.RetrievalModes)
	}

	meeting, err := document.FindByID(cfg.KnowledgeDir(), meetingID)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []map[string]any{
		{"lifecycle": "superseded"},
		{"lifecycle": "current", "valid_from": "2999-01-01"},
		{"valid_from": nil, "valid_until": "2000-01-01"},
	} {
		for key, value := range change {
			if value == nil {
				delete(meeting.Metadata.Extra, key)
			} else {
				meeting.Metadata.Extra[key] = value
			}
		}
		rewrite(t, meeting)
		if _, err := Update(cfg, false); err != nil {
			t.Fatal(err)
		}
		if hits(search(t, cfg, "团队会议记录"), meetingID) {
			t.Fatalf("default query returned inactive knowledge after %v", change)
		}
		withInactive, err := Search(cfg, "团队会议记录", SearchOptions{Limit: 8, IncludeInactive: true})
		if err != nil || !hits(withInactive, meetingID) {
			t.Fatalf("include-inactive omitted knowledge after %v: %#v %v", change, withInactive, err)
		}
	}
}

func TestUpdatePicksUpHandEditsMovesAndDeletes(t *testing.T) {
	cfg := indexWiki(t)
	first := writeKnowledge(t, cfg, 1, "First", "# First\n\nFirstNeedle.\n")
	second := writeKnowledge(t, cfg, 2, "Second", "# Second\n\nSecondNeedle.\n")
	if _, err := Rebuild(cfg); err != nil {
		t.Fatal(err)
	}
	firstDoc, _ := document.FindByID(cfg.KnowledgeDir(), first)
	firstDoc.Body = []byte("# First\n\nEditedByHandNeedle.\n")
	rewrite(t, firstDoc)
	secondDoc, _ := document.FindByID(cfg.KnowledgeDir(), second)
	moved := filepath.Join(cfg.KnowledgeDir(), "renamed-by-hand.md")
	if err := os.Rename(secondDoc.Path, moved); err != nil {
		t.Fatal(err)
	}
	writeKnowledge(t, cfg, 3, "Third", "# Third\n\nThirdNeedle.\n")

	before, err := os.ReadFile(DBPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Update(cfg, true)
	if err != nil || !plan.DryRun || plan.Added != 2 || plan.Changed != 1 || plan.Deleted != 1 {
		t.Fatalf("bad update plan %#v %v", plan, err)
	}
	after, err := os.ReadFile(DBPath(cfg))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("dry-run changed the index: %v", err)
	}
	result, err := Update(cfg, false)
	if err != nil || result.Documents != 3 || result.Mode != "incremental" {
		t.Fatalf("bad incremental update %#v %v", result, err)
	}
	if !hits(search(t, cfg, "EditedByHandNeedle"), first) || hits(search(t, cfg, "FirstNeedle"), first) {
		t.Fatal("hand edit was not reindexed")
	}
	moveHit := search(t, cfg, "SecondNeedle")
	if !hits(moveHit, second) || moveHit.Candidates[0].Path != "knowledge/renamed-by-hand.md" {
		t.Fatalf("moved file was not reindexed at its new path: %#v", moveHit)
	}
	if err := os.Remove(moved); err != nil {
		t.Fatal(err)
	}
	if result, err := Update(cfg, false); err != nil || result.Deleted != 1 || hits(search(t, cfg, "SecondNeedle"), second) {
		t.Fatalf("deleted file stayed indexed: %#v %v", result, err)
	}
	if unchanged, err := Update(cfg, false); err != nil || unchanged.Unchanged != 2 || unchanged.Added+unchanged.Changed+unchanged.Deleted != 0 {
		t.Fatalf("unchanged files were reprocessed: %#v %v", unchanged, err)
	}
}

func TestUnreadableAndDuplicateFilesAreSkippedWithWarnings(t *testing.T) {
	cfg := indexWiki(t)
	good := writeKnowledge(t, cfg, 1, "Good", "# Good\n\nGoodNeedle.\n")
	broken := filepath.Join(cfg.KnowledgeDir(), "broken.md")
	if err := os.WriteFile(broken, []byte("---\ntitle: [unterminated\n---\n# Broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	noType := filepath.Join(cfg.KnowledgeDir(), "no-type.md")
	if err := os.WriteFile(noType, []byte("---\nid: know_01arz3ndektsv4rrffq69g5fbb\ntitle: Missing type\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	goodDoc, _ := document.FindByID(cfg.KnowledgeDir(), good)
	duplicate := filepath.Join(cfg.KnowledgeDir(), "zz-copy.md")
	data, _ := os.ReadFile(goodDoc.Path)
	if err := os.WriteFile(duplicate, data, 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := Rebuild(cfg)
	if err != nil {
		t.Fatalf("one bad file blocked the whole index: %v", err)
	}
	if result.Documents != 1 || result.Skipped != 3 || len(result.Warnings) != 3 {
		t.Fatalf("bad files were not skipped with warnings: %#v", result)
	}
	for _, path := range []string{"broken.md", "no-type.md", "zz-copy.md"} {
		if !strings.Contains(strings.Join(result.Warnings, "\n"), path) {
			t.Fatalf("warnings omit %s: %v", path, result.Warnings)
		}
	}
	if !hits(search(t, cfg, "GoodNeedle"), good) {
		t.Fatal("valid knowledge was not indexed")
	}
	if err := os.Remove(duplicate); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, []byte("---\nid: know_01arz3ndektsv4rrffq69g5fbc\ntype: note\ntitle: Fixed\n---\n# Fixed\n\nFixedNeedle.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if result, err := Update(cfg, false); err != nil || result.Documents != 2 || result.Skipped != 1 {
		t.Fatalf("fixed file did not re-enter the index: %#v %v", result, err)
	}
}

func TestRefreshUsesExistingIndexWhileLocked(t *testing.T) {
	cfg := indexWiki(t)
	writeKnowledge(t, cfg, 1, "Indexed", "# Indexed\n\nIndexedNeedle.\n")
	if _, _, err := Refresh(cfg); err != nil {
		t.Fatal(err)
	}
	writeKnowledge(t, cfg, 2, "Pending", "# Pending\n\nPendingNeedle.\n")
	lock, err := vault.AcquireWrite(cfg, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	result, warnings, err := Refresh(cfg)
	if err != nil || result != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "lock") {
		t.Fatalf("locked refresh did not fall back to the existing index: %#v %v %v", result, warnings, err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	result, warnings, err = Refresh(cfg)
	if err != nil || len(warnings) != 0 || result.Added != 1 {
		t.Fatalf("refresh did not pick up the new file: %#v %v %v", result, warnings, err)
	}
}

func TestListReturnsCatalogAndFiltersInactive(t *testing.T) {
	cfg := indexWiki(t)
	active := writeKnowledge(t, cfg, 1, "Active", "# Active\n")
	retired := writeKnowledge(t, cfg, 2, "Retired", "# Retired\n")
	doc, _ := document.FindByID(cfg.KnowledgeDir(), retired)
	doc.Metadata.Extra["lifecycle"] = "retracted"
	doc.Metadata.Aliases = []string{"Old name"}
	rewrite(t, doc)
	if _, err := Rebuild(cfg); err != nil {
		t.Fatal(err)
	}
	entries, err := List(cfg, false, time.Now())
	if err != nil || len(entries) != 1 || entries[0].KnowledgeID != active || entries[0].Properties["description"] != "Active description" {
		t.Fatalf("catalog is wrong: %#v %v", entries, err)
	}
	all, err := List(cfg, true, time.Now())
	if err != nil || len(all) != 2 || all[1].KnowledgeID != retired || len(all[1].Aliases) != 1 {
		t.Fatalf("include-inactive catalog is wrong: %#v %v", all, err)
	}
}

func indexWiki(t *testing.T) *config.Instance {
	t.Helper()
	result, err := vault.Init(vault.InitOptions{Path: filepath.Join(t.TempDir(), "wiki"), Name: "index-test", Template: "personal"})
	if err != nil {
		t.Fatal(err)
	}
	return result.Config
}

// rewrite saves a document and bumps its mtime so size/mtime change detection
// sees the edit even on coarse-grained filesystems.
func rewrite(t *testing.T, doc *document.Document) {
	t.Helper()
	info, err := os.Stat(doc.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := document.Write(doc.Path, doc.Metadata, doc.Body); err != nil {
		t.Fatal(err)
	}
	later := info.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(doc.Path, later, later); err != nil {
		t.Fatal(err)
	}
}

func writeKnowledge(t *testing.T, cfg *config.Instance, ordinal int, title, body string) string {
	t.Helper()
	alphabet := "0123456789abcdefghjkmnpqrstvwxyz"
	id := "know_01arz3ndektsv4rrffq69g5fa" + string(alphabet[ordinal%len(alphabet)])
	meta := document.Metadata{
		ID: id, Type: "note", Title: title,
		PublishedAt: "2026-08-09T00:00:00Z", UpdatedAt: "2026-08-09T00:00:00Z",
		Extra: map[string]any{"category": "learning", "description": title + " description", "lifecycle": "current"},
	}
	path := filepath.Join(cfg.Root, filepath.FromSlash(document.KnowledgePath(cfg.Paths.Knowledge, meta)))
	if err := document.Write(path, meta, []byte(body)); err != nil {
		t.Fatal(err)
	}
	return id
}
