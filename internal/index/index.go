package index

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"llm-wiki/internal/config"
	"llm-wiki/internal/document"
	"llm-wiki/internal/governance"
	"llm-wiki/internal/sqlite3simple"
	"llm-wiki/internal/vault"
)

const (
	SchemaVersion       = 2
	QueryPlannerVersion = "1"
)

type Status struct {
	Exists              bool   `json:"exists"`
	SchemaVersion       int    `json:"schema_version,omitempty"`
	BuiltAt             string `json:"built_at,omitempty"`
	Tokenizer           string `json:"tokenizer,omitempty"`
	TokenizerVersion    string `json:"tokenizer_version,omitempty"`
	TokenizerCommit     string `json:"tokenizer_commit,omitempty"`
	QueryPlannerVersion string `json:"query_planner_version,omitempty"`
	ContentPackHash     string `json:"content_pack_hash,omitempty"`
	Documents           int    `json:"documents"`
	Chunks              int    `json:"chunks"`
	Path                string `json:"path"`
}

// UpdateResult reports one synchronization between Knowledge files and the
// index. Files that cannot be indexed are skipped and reported in Warnings.
type UpdateResult struct {
	Mode        string   `json:"mode"`
	DryRun      bool     `json:"dry_run"`
	Added       int      `json:"added"`
	Changed     int      `json:"changed"`
	Deleted     int      `json:"deleted"`
	Unchanged   int      `json:"unchanged"`
	Skipped     int      `json:"skipped"`
	Documents   int      `json:"documents"`
	Chunks      int      `json:"chunks"`
	UpdatedAt   string   `json:"updated_at"`
	FullRebuild bool     `json:"full_rebuild"`
	Warnings    []string `json:"-"`
}

type Candidate struct {
	KnowledgeID   string            `json:"knowledge_id"`
	Title         string            `json:"title"`
	Type          string            `json:"type"`
	Path          string            `json:"path"`
	ChunkID       string            `json:"chunk_id"`
	Ordinal       int               `json:"ordinal"`
	HeadingPath   string            `json:"heading_path,omitempty"`
	Body          string            `json:"body"`
	StartLine     int               `json:"start_line"`
	EndLine       int               `json:"end_line"`
	Score         float64           `json:"score"`
	RetrievalMode string            `json:"retrieval_mode"`
	Metadata      document.Metadata `json:"metadata"`
}

type SearchResult struct {
	NormalizedQuery string
	RetrievalModes  []string
	Candidates      []Candidate
}

type SearchOptions struct {
	Limit           int
	IncludeInactive bool
	Now             time.Time
}

// Entry is one catalog row returned by List.
type Entry struct {
	KnowledgeID string         `json:"knowledge_id"`
	Title       string         `json:"title"`
	Type        string         `json:"type"`
	Path        string         `json:"path"`
	UpdatedAt   string         `json:"updated_at,omitempty"`
	Aliases     []string       `json:"aliases,omitempty"`
	Tags        []string       `json:"tags,omitempty"`
	Properties  map[string]any `json:"properties,omitempty"`
}

var ErrNoSearchTerms = errors.New("query contains no searchable terms")

type chunk struct {
	ID          string
	Ordinal     int
	HeadingPath string
	Body        string
	StartLine   int
	EndLine     int
}

type fileState struct {
	id      string
	size    int64
	mtimeNS int64
}

type parsedFile struct {
	rel   string
	state fileState
	doc   *document.Document
}

type syncPlan struct {
	result  *UpdateResult
	deletes []string
	inserts []parsedFile
}

func DBPath(cfg *config.Instance) string {
	return filepath.Join(cfg.RuntimeDir(), "index.sqlite")
}

// RelPath returns the index location relative to the wiki root.
func RelPath(cfg *config.Instance) string {
	return filepath.ToSlash(filepath.Join(cfg.Paths.Runtime, "index.sqlite"))
}

// Rebuild builds a complete index in a temporary database and swaps it in.
func Rebuild(cfg *config.Instance) (*UpdateResult, error) {
	lock, err := vault.AcquireWrite(cfg, 5*time.Second)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	return rebuildLocked(cfg)
}

// Update synchronizes the index with Knowledge files. A missing index or a
// changed tokenizer, planner, chunking, or content pack triggers a rebuild.
func Update(cfg *config.Instance, dryRun bool) (*UpdateResult, error) {
	if !dryRun {
		lock, err := vault.AcquireWrite(cfg, 5*time.Second)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
	}
	return updateLocked(cfg, dryRun)
}

// Refresh brings the index up to date before a read. When another writer
// holds the lock, an existing index is used as-is and a warning is returned.
func Refresh(cfg *config.Instance) (*UpdateResult, []string, error) {
	lock, err := vault.AcquireWrite(cfg, 2*time.Second)
	if errors.Is(err, vault.ErrLocked) {
		if _, statErr := os.Stat(DBPath(cfg)); statErr != nil {
			return nil, nil, err
		}
		return nil, []string{"index was not refreshed because another writer holds the wiki lock; results may be stale"}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer lock.Close()
	result, err := updateLocked(cfg, false)
	if err != nil {
		return nil, nil, err
	}
	return result, result.Warnings, nil
}

func updateLocked(cfg *config.Instance, dryRun bool) (*UpdateResult, error) {
	if err := vault.EnsureSafeManagedPaths(cfg); err != nil {
		return nil, err
	}
	policy, err := governance.Load(cfg)
	if err != nil {
		return nil, err
	}
	path := DBPath(cfg)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return fullOrPreview(cfg, policy, dryRun)
	} else if err != nil {
		return nil, err
	}
	var db *sql.DB
	if dryRun {
		db, err = openDBReadOnly(path)
	} else {
		db, err = openDB(path)
	}
	if err != nil {
		return nil, err
	}
	defer db.Close()
	expected, err := expectedMeta(cfg, policy)
	if err != nil {
		return nil, err
	}
	existing, metaErr := readIndexed(db, expected)
	if metaErr != nil {
		db.Close()
		return fullOrPreview(cfg, policy, dryRun)
	}
	plan, err := planSync(cfg, existing)
	if err != nil {
		return nil, err
	}
	plan.result.Mode = "incremental"
	plan.result.DryRun = dryRun
	if dryRun {
		return plan.result, nil
	}
	if len(plan.deletes) == 0 && len(plan.inserts) == 0 {
		if err := db.QueryRow(`SELECT count(*) FROM chunks`).Scan(&plan.result.Chunks); err != nil {
			return nil, err
		}
		return plan.result, nil
	}
	if _, err := db.Exec("PRAGMA journal_mode=DELETE; PRAGMA synchronous=FULL;"); err != nil {
		return nil, err
	}
	if err := applySync(db, cfg, policy, plan, map[string]string{"built_at": plan.result.UpdatedAt}); err != nil {
		return nil, err
	}
	return plan.result, nil
}

func fullOrPreview(cfg *config.Instance, policy *governance.Policy, dryRun bool) (*UpdateResult, error) {
	if !dryRun {
		return rebuildWithPolicy(cfg, policy)
	}
	plan, err := planSync(cfg, map[string]fileState{})
	if err != nil {
		return nil, err
	}
	plan.result.Mode, plan.result.DryRun, plan.result.FullRebuild = "full", true, true
	return plan.result, nil
}

func rebuildLocked(cfg *config.Instance) (*UpdateResult, error) {
	if err := vault.EnsureSafeManagedPaths(cfg); err != nil {
		return nil, err
	}
	policy, err := governance.Load(cfg)
	if err != nil {
		return nil, err
	}
	return rebuildWithPolicy(cfg, policy)
}

func rebuildWithPolicy(cfg *config.Instance, policy *governance.Policy) (*UpdateResult, error) {
	plan, err := planSync(cfg, map[string]fileState{})
	if err != nil {
		return nil, err
	}
	plan.result.Mode, plan.result.FullRebuild = "full", true
	meta, err := expectedMeta(cfg, policy)
	if err != nil {
		return nil, err
	}
	meta["built_at"] = plan.result.UpdatedAt
	if err := os.MkdirAll(cfg.RuntimeDir(), 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(cfg.RuntimeDir(), "index-rebuild-*.sqlite")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	defer os.Remove(tmpPath)
	db, err := openDB(tmpPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA journal_mode=DELETE; PRAGMA synchronous=FULL;"); err != nil {
		return nil, err
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		return nil, fmt.Errorf("create index schema: %w", err)
	}
	if err := applySync(db, cfg, policy, plan, meta); err != nil {
		return nil, err
	}
	if err := db.Close(); err != nil {
		return nil, err
	}
	if err := swapFile(tmpPath, DBPath(cfg)); err != nil {
		return nil, err
	}
	return plan.result, nil
}

func expectedMeta(cfg *config.Instance, policy *governance.Policy) (map[string]string, error) {
	policyHash, err := policy.Hash()
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"schema_version":        fmt.Sprintf("%d", SchemaVersion),
		"wiki_id":               cfg.InstanceID,
		"tokenizer":             sqlite3simple.TokenizerName,
		"tokenizer_version":     sqlite3simple.TokenizerVersion,
		"tokenizer_commit":      sqlite3simple.TokenizerCommit,
		"query_planner_version": QueryPlannerVersion,
		"chunking":              fmt.Sprintf("%d/%d", cfg.Index.ChunkMaxChars, cfg.Index.ChunkOverlapChars),
		"content_pack_hash":     policyHash,
	}, nil
}

// readIndexed returns indexed file states, or an error when the stored
// metadata no longer matches and the index must be rebuilt.
func readIndexed(db *sql.DB, expected map[string]string) (map[string]fileState, error) {
	for key, value := range expected {
		var actual string
		if err := db.QueryRow(`SELECT value FROM meta WHERE key=?`, key).Scan(&actual); err != nil {
			return nil, fmt.Errorf("index metadata %s is missing: %w", key, err)
		}
		if actual != value {
			return nil, fmt.Errorf("index metadata %s changed", key)
		}
	}
	rows, err := db.Query(`SELECT path,id,size,mtime_ns FROM documents`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]fileState{}
	for rows.Next() {
		var rel string
		var state fileState
		if err := rows.Scan(&rel, &state.id, &state.size, &state.mtimeNS); err != nil {
			return nil, err
		}
		out[rel] = state
	}
	return out, rows.Err()
}

// planSync compares Knowledge files with indexed states by size and mtime and
// parses only new or changed files. Unreadable files and later duplicates of
// an ID are skipped with a warning.
func planSync(cfg *config.Instance, existing map[string]fileState) (*syncPlan, error) {
	if _, err := os.Stat(cfg.KnowledgeDir()); err != nil {
		return nil, err
	}
	result := &UpdateResult{UpdatedAt: time.Now().Format(time.RFC3339), Warnings: []string{}}
	files, warnings := listKnowledgeFiles(cfg)
	result.Warnings = append(result.Warnings, warnings...)
	plan := &syncPlan{result: result}
	kept := map[string]string{}
	seen := map[string]bool{}
	for _, file := range files {
		seen[file.rel] = true
		old, indexed := existing[file.rel]
		if indexed && old.size == file.state.size && old.mtimeNS == file.state.mtimeNS {
			if prior, dup := kept[old.id]; dup {
				result.Warnings = append(result.Warnings, fmt.Sprintf("skipped %s: duplicate knowledge id %s also used by %s", file.rel, old.id, prior))
				plan.deletes = append(plan.deletes, file.rel)
				result.Skipped++
				continue
			}
			kept[old.id] = file.rel
			result.Unchanged++
			continue
		}
		if indexed {
			plan.deletes = append(plan.deletes, file.rel)
		}
		doc, err := document.Read(filepath.Join(cfg.Root, filepath.FromSlash(file.rel)))
		if err == nil {
			err = doc.Validate("knowledge")
		}
		if err == nil {
			if prior, dup := kept[doc.Metadata.ID]; dup {
				err = fmt.Errorf("duplicate knowledge id %s also used by %s", doc.Metadata.ID, prior)
			}
		}
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("skipped %s: %v", file.rel, err))
			result.Skipped++
			continue
		}
		kept[doc.Metadata.ID] = file.rel
		file.state.id = doc.Metadata.ID
		plan.inserts = append(plan.inserts, parsedFile{rel: file.rel, state: file.state, doc: doc})
		if indexed {
			result.Changed++
		} else {
			result.Added++
		}
	}
	for rel := range existing {
		if !seen[rel] {
			plan.deletes = append(plan.deletes, rel)
			result.Deleted++
		}
	}
	sort.Strings(plan.deletes)
	result.Documents = result.Unchanged + result.Added + result.Changed
	result.Warnings = governance.SortedWarnings(result.Warnings)
	return plan, nil
}

func listKnowledgeFiles(cfg *config.Instance) ([]parsedFile, []string) {
	var files []parsedFile
	var warnings []string
	_ = filepath.WalkDir(cfg.KnowledgeDir(), func(path string, entry os.DirEntry, walkErr error) error {
		rel, _ := filepath.Rel(cfg.Root, path)
		rel = filepath.ToSlash(rel)
		if walkErr != nil {
			warnings = append(warnings, fmt.Sprintf("skipped %s: %v", rel, walkErr))
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			warnings = append(warnings, fmt.Sprintf("skipped %s: symbolic links are not indexed", rel))
			return nil
		}
		if entry.IsDir() && strings.HasSuffix(entry.Name(), ".assets") {
			return filepath.SkipDir
		}
		if entry.IsDir() || strings.ToLower(filepath.Ext(entry.Name())) != ".md" {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("skipped %s: %v", rel, err))
			return nil
		}
		files = append(files, parsedFile{rel: rel, state: fileState{size: info.Size(), mtimeNS: info.ModTime().UnixNano()}})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	return files, warnings
}

func applySync(db *sql.DB, cfg *config.Instance, policy *governance.Policy, plan *syncPlan, meta map[string]string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, rel := range plan.deletes {
		if err := deletePath(tx, rel); err != nil {
			return err
		}
	}
	for _, item := range plan.inserts {
		if err := insertDocument(tx, cfg, policy, item); err != nil {
			return fmt.Errorf("index %s: %w", item.rel, err)
		}
	}
	for key, value := range meta {
		if _, err := tx.Exec(`INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value); err != nil {
			return err
		}
	}
	if err := tx.QueryRow(`SELECT count(*) FROM chunks`).Scan(&plan.result.Chunks); err != nil {
		return err
	}
	return tx.Commit()
}

func deletePath(tx *sql.Tx, rel string) error {
	var id string
	err := tx.QueryRow(`SELECT id FROM documents WHERE path=?`, rel).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, statement := range []string{
		`DELETE FROM chunks_fts WHERE document_id=?`,
		`DELETE FROM chunks WHERE document_id=?`,
		`DELETE FROM documents WHERE id=?`,
	} {
		if _, err := tx.Exec(statement, id); err != nil {
			return err
		}
	}
	return nil
}

func insertDocument(tx *sql.Tx, cfg *config.Instance, policy *governance.Policy, item parsedFile) error {
	meta := item.doc.Metadata
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	retrieval := policy.RetrievalConstraints(meta)
	if _, err := tx.Exec(`INSERT INTO documents(id,path,type,title,updated_at,metadata_json,size,mtime_ns,retrieval_active,retrieval_from_unix,retrieval_until_unix)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, meta.ID, item.rel, meta.Type, meta.Title, meta.UpdatedAt, string(metaJSON),
		item.state.size, item.state.mtimeNS, retrieval.Active, nullableInt64(retrieval.NotBeforeUnix), nullableInt64(retrieval.NotAfterUnix)); err != nil {
		return err
	}
	properties := propertySearchText(meta)
	for _, c := range makeChunks(meta.ID, item.doc.Body, cfg.Index.ChunkMaxChars, cfg.Index.ChunkOverlapChars) {
		if _, err := tx.Exec(`INSERT INTO chunks(id,document_id,ordinal,heading_path,body,start_line,end_line) VALUES(?,?,?,?,?,?,?)`,
			c.ID, meta.ID, c.Ordinal, c.HeadingPath, c.Body, c.StartLine, c.EndLine); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO chunks_fts(document_id,chunk_id,title,headings,properties,body) VALUES(?,?,?,?,?,?)`,
			meta.ID, c.ID, meta.Title, c.HeadingPath, properties, c.Body); err != nil {
			return err
		}
	}
	return nil
}

func GetStatus(cfg *config.Instance) (*Status, error) {
	status := &Status{Path: RelPath(cfg)}
	if _, err := os.Stat(DBPath(cfg)); errors.Is(err, os.ErrNotExist) {
		return status, nil
	} else if err != nil {
		return nil, err
	}
	status.Exists = true
	db, err := openDBReadOnly(DBPath(cfg))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	values := map[string]*string{
		"built_at": &status.BuiltAt, "tokenizer": &status.Tokenizer, "tokenizer_version": &status.TokenizerVersion,
		"tokenizer_commit": &status.TokenizerCommit, "query_planner_version": &status.QueryPlannerVersion,
		"content_pack_hash": &status.ContentPackHash,
	}
	var versionText string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&versionText); err != nil {
		return nil, err
	}
	fmt.Sscanf(versionText, "%d", &status.SchemaVersion)
	for key, target := range values {
		_ = db.QueryRow(`SELECT value FROM meta WHERE key=?`, key).Scan(target)
	}
	if status.SchemaVersion != SchemaVersion {
		return status, nil
	}
	if err := db.QueryRow(`SELECT count(*) FROM documents`).Scan(&status.Documents); err != nil {
		return nil, err
	}
	if err := db.QueryRow(`SELECT count(*) FROM chunks`).Scan(&status.Chunks); err != nil {
		return nil, err
	}
	return status, nil
}

func openDB(path string) (*sql.DB, error) {
	if err := sqlite3simple.RegistrationError(); err != nil {
		return nil, err
	}
	return sql.Open(sqlite3simple.DriverName, path)
}

func openDBReadOnly(path string) (*sql.DB, error) {
	if err := sqlite3simple.RegistrationError(); err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro"}).String()
	return sql.Open(sqlite3simple.DriverName, dsn)
}

func ProbeTokenizer(cfg *config.Instance) error {
	db, err := openDBReadOnly(DBPath(cfg))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	var generated string
	if err := db.QueryRow(`SELECT simple_query('中文检索', 0)`).Scan(&generated); err != nil {
		return fmt.Errorf("simple_query probe: %w", err)
	}
	if generated == "" {
		return errors.New("simple_query probe returned an empty query")
	}
	if _, err := db.Exec(`DROP TABLE IF EXISTS temp.simple_tokenizer_probe`); err != nil {
		return fmt.Errorf("reset simple tokenizer probe: %w", err)
	}
	if _, err := db.Exec(`CREATE VIRTUAL TABLE temp.simple_tokenizer_probe USING fts5(text, tokenize='simple 0')`); err != nil {
		return fmt.Errorf("create simple tokenizer probe: %w", err)
	}
	defer db.Exec(`DROP TABLE IF EXISTS temp.simple_tokenizer_probe`)
	if _, err := db.Exec(`INSERT INTO temp.simple_tokenizer_probe(text) VALUES('中文检索')`); err != nil {
		return fmt.Errorf("insert simple tokenizer probe: %w", err)
	}
	var matches int
	if err := db.QueryRow(`SELECT count(*) FROM temp.simple_tokenizer_probe WHERE text MATCH simple_query('中文检索', 0)`).Scan(&matches); err != nil {
		return fmt.Errorf("query simple tokenizer probe: %w", err)
	}
	if matches != 1 {
		return fmt.Errorf("simple tokenizer probe returned %d matches, expected 1", matches)
	}
	return nil
}

// Search runs the strict pass and, when results are insufficient, the relaxed
// pass. Callers refresh the index first.
func Search(cfg *config.Instance, question string, opts SearchOptions) (*SearchResult, error) {
	normalized := normalizeQuery(question)
	if normalized == "" {
		return nil, ErrNoSearchTerms
	}
	if opts.Limit <= 0 {
		opts.Limit = 8
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	db, err := openExisting(cfg)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	result := &SearchResult{NormalizedQuery: normalized, RetrievalModes: []string{"strict"}, Candidates: []Candidate{}}
	fetchLimit := opts.Limit * 4
	filter := !opts.IncludeInactive
	strict, err := searchLevel(db, normalized, fetchLimit, true, "strict", filter, opts.Now.Unix())
	if err != nil {
		return nil, err
	}
	result.Candidates = mergeCandidates(result.Candidates, strict, opts.Limit)
	if len(result.Candidates) < opts.Limit {
		if relaxed := relaxedQuery(normalized); relaxed != "" {
			result.RetrievalModes = append(result.RetrievalModes, "relaxed")
			items, err := searchLevel(db, relaxed, fetchLimit, false, "relaxed", filter, opts.Now.Unix())
			if err != nil {
				return nil, err
			}
			result.Candidates = mergeCandidates(result.Candidates, items, opts.Limit)
		}
	}
	return result, nil
}

// List returns the catalog of indexed knowledge ordered by type and title.
func List(cfg *config.Instance, includeInactive bool, now time.Time) ([]Entry, error) {
	if now.IsZero() {
		now = time.Now()
	}
	db, err := openExisting(cfg)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	query := `SELECT id,path,type,title,updated_at,metadata_json FROM documents d`
	args := []any{}
	if !includeInactive {
		query += ` WHERE ` + activeFilter
		args = append(args, now.Unix(), now.Unix())
	}
	rows, err := db.Query(query+` ORDER BY type,title,id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		var entry Entry
		var updatedAt sql.NullString
		var metaJSON string
		if err := rows.Scan(&entry.KnowledgeID, &entry.Path, &entry.Type, &entry.Title, &updatedAt, &metaJSON); err != nil {
			return nil, err
		}
		var meta document.Metadata
		if err := json.Unmarshal([]byte(metaJSON), &meta); err != nil {
			return nil, err
		}
		entry.UpdatedAt, entry.Aliases, entry.Tags, entry.Properties = updatedAt.String, meta.Aliases, meta.Tags, meta.Extra
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func openExisting(cfg *config.Instance) (*sql.DB, error) {
	if _, err := os.Stat(DBPath(cfg)); err != nil {
		return nil, err
	}
	return openDBReadOnly(DBPath(cfg))
}

const activeFilter = `d.retrieval_active=1 AND (d.retrieval_from_unix IS NULL OR d.retrieval_from_unix<=?) AND (d.retrieval_until_unix IS NULL OR d.retrieval_until_unix>=?)`

func searchLevel(db *sql.DB, query string, limit int, useSimpleQuery bool, mode string, filterInactive bool, nowUnix int64) ([]Candidate, error) {
	matchExpression := "?"
	if useSimpleQuery {
		matchExpression = "simple_query(?, 0)"
	}
	lifecycleFilter := ""
	args := []any{query}
	if filterInactive {
		lifecycleFilter = "AND " + activeFilter
		args = append(args, nowUnix, nowUnix)
	}
	args = append(args, limit)
	rows, err := db.Query(fmt.Sprintf(`
		SELECT d.id,d.path,d.title,d.type,d.metadata_json,c.id,c.ordinal,c.heading_path,c.body,c.start_line,c.end_line,
		       bm25(chunks_fts,0.0,0.0,8.0,4.0,6.0,1.0) AS rank
		FROM chunks_fts
		JOIN chunks c ON c.id=chunks_fts.chunk_id
		JOIN documents d ON d.id=c.document_id
		WHERE chunks_fts MATCH %s %s
		ORDER BY rank ASC,d.id ASC,c.ordinal ASC LIMIT ?`, matchExpression, lifecycleFilter), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Candidate
	for rows.Next() {
		var item Candidate
		var metaJSON string
		var heading sql.NullString
		var rank float64
		if err := rows.Scan(&item.KnowledgeID, &item.Path, &item.Title, &item.Type, &metaJSON, &item.ChunkID, &item.Ordinal,
			&heading, &item.Body, &item.StartLine, &item.EndLine, &rank); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(metaJSON), &item.Metadata); err != nil {
			return nil, err
		}
		item.HeadingPath = heading.String
		item.Score = -rank
		item.RetrievalMode = mode
		out = append(out, item)
	}
	return out, rows.Err()
}

func mergeCandidates(current, incoming []Candidate, limit int) []Candidate {
	seenChunks := make(map[string]bool, len(current))
	perDocument := make(map[string]int, len(current))
	for _, candidate := range current {
		seenChunks[candidate.ChunkID] = true
		perDocument[candidate.KnowledgeID]++
	}
	for _, candidate := range incoming {
		if len(current) >= limit {
			break
		}
		if seenChunks[candidate.ChunkID] || perDocument[candidate.KnowledgeID] >= 2 {
			continue
		}
		seenChunks[candidate.ChunkID] = true
		perDocument[candidate.KnowledgeID]++
		current = append(current, candidate)
	}
	return current
}

func makeChunks(documentID string, body []byte, maxChars, overlap int) []chunk {
	normalized := string(document.NormalizeMarkdownBody(body))
	if normalized == "" {
		return nil
	}
	lines := strings.Split(normalized, "\n")
	headingAtLine := make([]string, len(lines))
	activeHeading := ""
	for i, line := range lines {
		if heading := headingText(line); heading != "" {
			activeHeading = heading
		}
		headingAtLine[i] = activeHeading
	}
	var out []chunk
	start := 0
	for start < len(lines) {
		end := start
		chars := 0
		heading := headingAtLine[start]
		for end < len(lines) {
			lineChars := utf8.RuneCountInString(lines[end]) + 1
			if end > start && chars+lineChars > maxChars {
				break
			}
			if h := headingText(lines[end]); h != "" {
				heading = h
			}
			chars += lineChars
			end++
		}
		if end == start {
			end++
		}
		text := strings.TrimSpace(strings.Join(lines[start:end], "\n"))
		if text != "" {
			ordinal := len(out)
			out = append(out, chunk{
				ID: fmt.Sprintf("%s:%04d", documentID, ordinal), Ordinal: ordinal,
				HeadingPath: heading, Body: text,
				StartLine: start + 1, EndLine: end,
			})
		}
		if end >= len(lines) {
			break
		}
		if overlap <= 0 {
			start = end
			continue
		}
		backChars := 0
		newStart := end
		for newStart > start && backChars < overlap {
			newStart--
			backChars += utf8.RuneCountInString(lines[newStart]) + 1
		}
		if newStart == start {
			start = end
		} else {
			start = newStart
		}
	}
	return out
}

func headingText(line string) string {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "#") {
		return ""
	}
	i := 0
	for i < len(trimmed) && trimmed[i] == '#' {
		i++
	}
	if i > 6 || i >= len(trimmed) || trimmed[i] != ' ' {
		return ""
	}
	return strings.TrimSpace(trimmed[i:])
}

func propertySearchText(meta document.Metadata) string {
	parts := make([]string, 0, len(meta.Tags)+len(meta.Aliases)+len(meta.Extra)*2)
	parts = append(parts, meta.Tags...)
	parts = append(parts, meta.Aliases...)
	keys := make([]string, 0, len(meta.Extra))
	for key := range meta.Extra {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value, err := json.Marshal(meta.Extra[key])
		if err != nil {
			continue
		}
		parts = append(parts, key, string(value))
	}
	return strings.Join(parts, " ")
}

func normalizeQuery(query string) string {
	for _, wrapper := range []string{"为什么", "是什么", "有什么", "请问", "怎么", "如何", "是否"} {
		query = strings.ReplaceAll(query, wrapper, " ")
	}
	var normalized strings.Builder
	lastSpace := true
	for _, r := range query {
		if strings.ContainsRune("的了吗呢", r) {
			continue
		}
		if unicode.Is(unicode.Han, r) || r == '_' || (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			if r >= 'A' && r <= 'Z' {
				r = unicode.ToLower(r)
			}
			normalized.WriteRune(r)
			lastSpace = false
			continue
		}
		if !lastSpace && normalized.Len() > 0 {
			normalized.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(normalized.String())
}

func relaxedQuery(normalized string) string {
	seen := map[string]bool{}
	var terms []string
	appendTerm := func(term string) {
		quoted := `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
		if !seen[quoted] {
			seen[quoted] = true
			terms = append(terms, quoted)
		}
	}
	for _, field := range strings.Fields(normalized) {
		var hanRun []rune
		var wordRun strings.Builder
		flushHan := func() {
			for i := 0; i+1 < len(hanRun); i++ {
				appendTerm(string(hanRun[i : i+2]))
			}
			hanRun = nil
		}
		flushWord := func() {
			if wordRun.Len() > 0 {
				appendTerm(wordRun.String())
				wordRun.Reset()
			}
		}
		for _, r := range field {
			if unicode.Is(unicode.Han, r) {
				flushWord()
				hanRun = append(hanRun, r)
			} else {
				flushHan()
				wordRun.WriteRune(r)
			}
		}
		flushHan()
		flushWord()
	}
	return strings.Join(terms, " OR ")
}

func nullableInt64(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func swapFile(staged, target string) error {
	backup := target + ".backup"
	os.Remove(backup)
	hadTarget := false
	if info, err := os.Lstat(target); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("index path %s is not a regular file", target)
		}
		if err := os.Rename(target, backup); err != nil {
			return err
		}
		hadTarget = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(staged, target); err != nil {
		if hadTarget {
			_ = os.Rename(backup, target)
		}
		return err
	}
	if hadTarget {
		_ = os.Remove(backup)
	}
	return nil
}

const schemaSQL = `
CREATE TABLE meta(key TEXT PRIMARY KEY,value TEXT NOT NULL);
CREATE TABLE documents(
  id TEXT PRIMARY KEY,path TEXT NOT NULL UNIQUE,type TEXT,title TEXT,updated_at TEXT,metadata_json TEXT NOT NULL,
  size INTEGER NOT NULL,mtime_ns INTEGER NOT NULL,
  retrieval_active INTEGER NOT NULL CHECK(retrieval_active IN (0,1)),retrieval_from_unix INTEGER,retrieval_until_unix INTEGER
);
CREATE TABLE chunks(
  id TEXT PRIMARY KEY,document_id TEXT NOT NULL,ordinal INTEGER NOT NULL,heading_path TEXT,
  body TEXT NOT NULL,start_line INTEGER,end_line INTEGER,
  UNIQUE(document_id,ordinal)
);
CREATE VIRTUAL TABLE chunks_fts USING fts5(
  document_id UNINDEXED,chunk_id UNINDEXED,title,headings,properties,body,
  tokenize='simple 0',
  prefix='2 3 4'
);
`
