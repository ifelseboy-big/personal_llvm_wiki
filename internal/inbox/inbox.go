package inbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"llm-wiki/internal/config"
	"llm-wiki/internal/document"
	"llm-wiki/internal/fsutil"
	"llm-wiki/internal/vault"
)

const (
	AttachmentsDir     = "attachments"
	DocsDir            = "docs"
	BatchSchemaVersion = 1
)

var ErrInputRejected = errors.New("inbox input rejected")

type AddOptions struct {
	Input          string
	Name           string
	Title          string
	Summary        string
	Source         string
	NoteFile       string
	BatchManifest  string
	AllowSensitive bool
	DryRun         bool
	Stdin          io.Reader
	Now            time.Time
}

type BatchManifest struct {
	SchemaVersion int         `json:"schema_version"`
	Items         []BatchItem `json:"items"`
}

type BatchItem struct {
	Input    string `json:"input"`
	NoteFile string `json:"note_file"`
	Name     string `json:"name,omitempty"`
	Title    string `json:"title,omitempty"`
	Summary  string `json:"summary,omitempty"`
	Source   string `json:"source,omitempty"`
}

type Added struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	ItemPath    string `json:"item_path"`
	IndexPath   string `json:"-"`
	PayloadPath string `json:"payload_path"`
	MediaType   string `json:"media_type"`
	Bytes       int64  `json:"bytes"`
}

type prepared struct {
	files    map[string][]byte
	result   Added
	topic    string
	title    string
	original string
	summary  string
}

type CleanOptions struct {
	IDs       []string
	Processed bool
	Yes       bool
	DryRun    bool
}

type CleanResult struct {
	IDs     []string `json:"ids"`
	Paths   []string `json:"paths"`
	DryRun  bool     `json:"dry_run"`
	Deleted int      `json:"deleted"`
}

func Add(cfg *config.Instance, opts AddOptions) ([]Added, error) {
	if err := vault.EnsureSafeManagedPaths(cfg); err != nil {
		return nil, err
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	var lock *vault.Lock
	var err error
	if !opts.DryRun {
		lock, err = vault.AcquireWrite(cfg, 5*time.Second)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
	}
	items, err := inputItems(cfg, opts)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInputRejected, err)
	}
	preparedItems := make([]prepared, 0, len(items))
	reserved := map[string]bool{}
	topics := map[string]string{}
	seenInputs := map[string]bool{}
	for _, item := range items {
		key := item.Input
		if key != "-" {
			key, err = filepath.Abs(key)
			if err != nil {
				return nil, err
			}
		}
		if seenInputs[key] {
			return nil, fmt.Errorf("duplicate batch input %q", item.Input)
		}
		seenInputs[key] = true
		entry, err := prepare(cfg, opts, item, reserved, topics)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInputRejected, err)
		}
		preparedItems = append(preparedItems, entry)
	}
	if err := addIndexes(cfg, preparedItems); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInputRejected, err)
	}
	if opts.DryRun {
		return addedResults(preparedItems), nil
	}
	if err := commit(cfg, preparedItems); err != nil {
		return nil, err
	}
	return addedResults(preparedItems), nil
}

func inputItems(cfg *config.Instance, opts AddOptions) ([]BatchItem, error) {
	if opts.BatchManifest != "" {
		if opts.Input != "" || opts.NoteFile != "" || opts.Name != "" || opts.Title != "" || opts.Summary != "" || opts.Source != "" {
			return nil, errors.New("batch manifest cannot be combined with single-input options")
		}
		data, err := readRegularLimited(opts.BatchManifest, cfg.Security.MaxInputBytes, true)
		if err != nil {
			return nil, err
		}
		var manifest BatchManifest
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&manifest); err != nil {
			return nil, fmt.Errorf("parse batch manifest: %w", err)
		}
		if manifest.SchemaVersion != BatchSchemaVersion || len(manifest.Items) == 0 {
			return nil, fmt.Errorf("batch manifest schema_version %d and non-empty items are required", BatchSchemaVersion)
		}
		base := filepath.Dir(opts.BatchManifest)
		for i := range manifest.Items {
			if manifest.Items[i].Input == "" {
				return nil, fmt.Errorf("batch item %d requires input", i)
			}
			if !filepath.IsAbs(manifest.Items[i].Input) {
				manifest.Items[i].Input = filepath.Join(base, manifest.Items[i].Input)
			}
			if manifest.Items[i].NoteFile != "" && !filepath.IsAbs(manifest.Items[i].NoteFile) {
				manifest.Items[i].NoteFile = filepath.Join(base, manifest.Items[i].NoteFile)
			}
		}
		return manifest.Items, nil
	}
	if opts.Input == "" {
		return nil, errors.New("input or --batch-manifest is required")
	}
	if opts.Input != "-" {
		info, err := os.Lstat(opts.Input)
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			return nil, errors.New("directory add requires --batch-manifest")
		}
	}
	return []BatchItem{{Input: opts.Input, NoteFile: opts.NoteFile, Name: opts.Name, Title: opts.Title, Summary: opts.Summary, Source: opts.Source}}, nil
}

func prepare(cfg *config.Instance, opts AddOptions, item BatchItem, reserved map[string]bool, topics map[string]string) (prepared, error) {
	item.Title, item.Source = strings.TrimSpace(item.Title), strings.TrimSpace(item.Source)
	item.Summary = strings.Join(strings.Fields(item.Summary), " ")
	if !utf8.ValidString(item.Summary) || strings.ContainsRune(item.Summary, 0) || utf8.RuneCountInString(item.Summary) > 500 {
		return prepared{}, errors.New("summary must be valid text of at most 500 characters")
	}
	var payload []byte
	var original string
	var err error
	if item.Input == "-" {
		if strings.TrimSpace(item.Name) == "" {
			return prepared{}, errors.New("stdin input requires --name")
		}
		payload, err = readLimited(opts.Stdin, cfg.Security.MaxInputBytes)
		original = item.Name
		if item.Source == "" {
			item.Source = "stdin"
		}
	} else {
		if cfg.Security.BlockSensitiveFiles && vault.IsSensitiveFile(item.Input) && !opts.AllowSensitive {
			return prepared{}, fmt.Errorf("sensitive file is blocked: %s", item.Input)
		}
		payload, err = readRegularLimited(item.Input, cfg.Security.MaxInputBytes, true)
		original = filepath.Base(item.Input)
		if item.Name != "" {
			original = item.Name
		}
		if item.Source == "" {
			item.Source = "file"
		}
	}
	if err != nil {
		return prepared{}, err
	}
	original = document.SafeBaseName(original)
	mediaType := mime.TypeByExtension(strings.ToLower(filepath.Ext(original)))
	if mediaType == "" {
		mediaType = http.DetectContentType(payload)
	}
	body := []byte(nil)
	var noteMeta document.Metadata
	inline := item.NoteFile == "" && utf8.Valid(payload) && !bytes.ContainsRune(payload, 0) &&
		(strings.HasPrefix(mediaType, "text/") || strings.EqualFold(filepath.Ext(original), ".md"))
	if inline {
		body = document.NormalizeMarkdownBody(payload)
	} else if item.NoteFile != "" {
		body, err = readRegularLimited(item.NoteFile, document.MaxMarkdownBytes-document.MaxFrontmatterBytes, true)
		if err != nil {
			return prepared{}, fmt.Errorf("read optional note: %w", err)
		}
	}
	body = document.NormalizeMarkdownBody(body)
	if item.NoteFile != "" && bytes.HasPrefix(body, []byte("---\n")) {
		noteMeta, body, err = document.Parse(body)
		if err != nil {
			return prepared{}, fmt.Errorf("parse input note: %w", err)
		}
		if noteMeta.ID != "" {
			return prepared{}, errors.New("capture input must not contain a managed id")
		}
		if item.Title == "" {
			item.Title = noteMeta.Title
		}
	}
	if item.Title == "" {
		item.Title = firstHeading(body)
	}
	if item.Title == "" {
		item.Title = strings.TrimSuffix(original, filepath.Ext(original))
	}
	if strings.TrimSpace(item.Title) == "" {
		item.Title = "untitled"
	}
	id, err := document.NewID("inbox", opts.Now)
	if err != nil {
		return prepared{}, err
	}
	topicRel := topics[item.Title]
	if topicRel == "" {
		topicRel, err = availableDirectory(cfg, cfg.Paths.Inbox, opts.Now.Format("2006-01-02")+"-"+readableName(item.Title), reserved)
		if err != nil {
			return prepared{}, err
		}
		topics[item.Title] = topicRel
	}
	itemRel, err := availablePath(cfg, filepath.Join(topicRel, DocsDir), readableName(strings.TrimSuffix(original, filepath.Ext(original)))+".md", reserved)
	if err != nil {
		return prepared{}, err
	}
	meta := document.Metadata{
		ID: id, Title: item.Title, Status: "pending", Source: item.Source,
		CapturedAt: opts.Now.Format(time.RFC3339), MediaType: mediaType, OriginalName: original,
		Tags: noteMeta.Tags, Aliases: noteMeta.Aliases, Extra: noteMeta.Extra,
	}
	files := map[string][]byte{}
	payloadRel := itemRel
	if !inline {
		payloadRel, err = availablePath(cfg, filepath.Join(topicRel, AttachmentsDir), readableName(original), reserved)
		if err != nil {
			return prepared{}, err
		}
		payloadLocal, err := filepath.Rel(filepath.Dir(itemRel), payloadRel)
		if err != nil {
			return prepared{}, err
		}
		meta.Payload = filepath.ToSlash(payloadLocal)
		files[payloadRel] = payload
		if len(body) == 0 {
			body = []byte(fmt.Sprintf("# %s\n\n[%s](<%s>)\n", item.Title, original, meta.Payload))
		}
	}
	itemBytes, err := document.Render(meta, body)
	if err != nil {
		return prepared{}, err
	}
	if len(itemBytes) > document.MaxMarkdownBytes {
		return prepared{}, errors.New("inbox note exceeds Markdown size limit")
	}
	files[itemRel] = itemBytes
	return prepared{files: files, topic: topicRel, title: item.Title, original: original, summary: item.Summary, result: Added{
		ID: id, Status: "pending", ItemPath: filepath.ToSlash(itemRel), PayloadPath: filepath.ToSlash(payloadRel),
		MediaType: mediaType, Bytes: int64(len(payload)),
	}}, nil
}

func addIndexes(cfg *config.Instance, items []prepared) error {
	byTopic := map[string][]int{}
	for i := range items {
		byTopic[items[i].topic] = append(byTopic[items[i].topic], i)
	}
	for topic, indexes := range byTopic {
		sort.Slice(indexes, func(i, j int) bool {
			return items[indexes[i]].result.ItemPath < items[indexes[j]].result.ItemPath
		})
		indexRel := filepath.Join(topic, "index.md")
		if err := fsutil.EnsureNoSymlinkPath(cfg.Root, filepath.Join(cfg.Root, indexRel)); err != nil {
			return err
		}
		var content strings.Builder
		fmt.Fprintf(&content, "# %s\n\n## 本次 Inbox 内容简述\n\n", indexText(items[indexes[0]].title))
		for _, i := range indexes {
			entry := items[i]
			summary := entry.summary
			if summary == "" {
				summary = fmt.Sprintf("收录与「%s」有关的 %s。", entry.title, entry.original)
			}
			fmt.Fprintf(&content, "- **%s**：%s\n", indexText(entry.original), indexText(summary))
		}
		content.WriteString("\n## 文档\n\n")
		for _, i := range indexes {
			entry := items[i]
			rel, err := filepath.Rel(topic, filepath.FromSlash(entry.result.ItemPath))
			if err != nil {
				return err
			}
			fmt.Fprintf(&content, "- [%s](<%s>)\n", indexText(entry.original), filepath.ToSlash(rel))
		}
		attachments := []string{}
		for _, i := range indexes {
			entry := items[i]
			if entry.result.PayloadPath == entry.result.ItemPath {
				continue
			}
			rel, err := filepath.Rel(topic, filepath.FromSlash(entry.result.PayloadPath))
			if err != nil {
				return err
			}
			attachments = append(attachments, fmt.Sprintf("- [%s](<%s>)\n", indexText(entry.original), filepath.ToSlash(rel)))
		}
		if len(attachments) != 0 {
			content.WriteString("\n## 附件\n\n")
			for _, attachment := range attachments {
				content.WriteString(attachment)
			}
		}
		if content.Len() > document.MaxMarkdownBytes {
			return errors.New("inbox index exceeds Markdown size limit")
		}
		items[indexes[0]].files[indexRel] = []byte(content.String())
		for _, i := range indexes {
			items[i].result.IndexPath = filepath.ToSlash(indexRel)
		}
	}
	return nil
}

func indexText(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	return strings.NewReplacer("\\", "\\\\", "*", "\\*", "_", "\\_", "`", "\\`", "[", "\\[", "]", "\\]", "<", "\\<", ">", "\\>").Replace(value)
}

func readableName(name string) string {
	name = document.SafeBaseName(strings.NewReplacer("/", "_", "\\", "_").Replace(name))
	// Leave room for collision suffixes on filesystems with 255-byte components.
	for len(name) > 180 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name
}

func availablePath(cfg *config.Instance, dir, name string, reserved map[string]bool) (string, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 1; ; n++ {
		candidate := name
		if n > 1 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		rel := filepath.Join(dir, candidate)
		path := filepath.Join(cfg.Root, rel)
		if err := fsutil.EnsureNoSymlinkPath(cfg.Root, path); err != nil {
			return "", err
		}
		if reserved[rel] {
			continue
		}
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			reserved[rel] = true
			return rel, nil
		} else if err != nil {
			return "", err
		}
	}
}

func availableDirectory(cfg *config.Instance, dir, name string, reserved map[string]bool) (string, error) {
	for n := 1; ; n++ {
		candidate := name
		if n > 1 {
			candidate = fmt.Sprintf("%s (%d)", name, n)
		}
		rel := filepath.Join(dir, candidate)
		path := filepath.Join(cfg.Root, rel)
		if err := fsutil.EnsureNoSymlinkPath(cfg.Root, path); err != nil {
			return "", err
		}
		if reserved[rel] {
			continue
		}
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			reserved[rel] = true
			return rel, nil
		} else if err != nil {
			return "", err
		}
	}
}

func commit(cfg *config.Instance, items []prepared) error {
	txnRoot, err := stagingDir(cfg, "inbox-add-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(txnRoot)
	files := map[string][]byte{}
	var paths []string
	for _, item := range items {
		for path, data := range item.files {
			paths = append(paths, path)
			files[path] = data
		}
	}
	sort.Strings(paths)
	for i, rel := range paths {
		if err := document.AtomicWrite(filepath.Join(txnRoot, fmt.Sprint(i)), files[rel], 0o600); err != nil {
			return err
		}
	}
	var committed, createdDirs []string
	rollback := func() {
		for i := len(committed) - 1; i >= 0; i-- {
			_ = os.Remove(committed[i])
		}
		for i := len(createdDirs) - 1; i >= 0; i-- {
			_ = os.Remove(createdDirs[i]) // Only remove an empty directory created by this capture.
		}
	}
	for i, rel := range paths {
		target := filepath.Join(cfg.Root, rel)
		if err := fsutil.EnsureNoSymlinkPath(cfg.Root, target); err != nil {
			rollback()
			return err
		}
		if err := createParents(cfg.Root, target, &createdDirs); err != nil {
			rollback()
			return err
		}
		stage := filepath.Join(txnRoot, fmt.Sprint(i))
		// Link then unlink installs a complete file without overwriting a concurrently created target.
		if err := os.Link(stage, target); err != nil {
			rollback()
			return err
		}
		committed = append(committed, target)
		if err := os.Remove(stage); err != nil {
			rollback()
			return err
		}
	}
	return nil
}

func createParents(root, target string, created *[]string) error {
	rel, err := filepath.Rel(root, filepath.Dir(target))
	if err != nil {
		return err
	}
	dir := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(dir, 0o700); err != nil {
				return err
			}
			*created = append(*created, dir)
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("inbox parent is not a regular directory: %s", dir)
		}
	}
	return nil
}

func addedResults(items []prepared) []Added {
	out := make([]Added, 0, len(items))
	for _, item := range items {
		out = append(out, item.result)
	}
	return out
}

// List reads registered notes at any path inside Inbox. Unregistered material is
// allowed in the workspace; it acquires an identity through inbox add before publication.
func List(cfg *config.Instance, status string) ([]*document.Document, []error) {
	if status != "" && status != "pending" && status != "processed" {
		return nil, []error{fmt.Errorf("invalid inbox status %q", status)}
	}
	if err := vault.EnsureSafeManagedPaths(cfg); err != nil {
		return nil, []error{err}
	}
	var docs []*document.Document
	var problems []error
	seen := map[string]string{}
	err := filepath.WalkDir(cfg.InboxDir(), func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if !errors.Is(walkErr, os.ErrNotExist) {
				problems = append(problems, walkErr)
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			problems = append(problems, fmt.Errorf("symbolic link is not allowed: %s", path))
			return nil
		}
		if entry.IsDir() {
			// Attachment directories and existing per-item payload directories
			// contain raw input, which may itself have Markdown frontmatter.
			if entry.Name() == AttachmentsDir || entry.Name() == "payload" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			return nil
		}
		doc, err := document.Read(path)
		if errors.Is(err, document.ErrFrontmatterRequired) {
			return nil
		}
		if err == nil && doc.Metadata.ID == "" {
			return nil
		}
		if err == nil {
			err = doc.Validate("inbox")
		}
		if err == nil {
			if prior, exists := seen[doc.Metadata.ID]; exists {
				err = &DuplicateIDError{ID: doc.Metadata.ID, First: prior, Second: path}
			}
			seen[doc.Metadata.ID] = path
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", path, err))
			return nil
		}
		if status == "" || doc.Metadata.Status == status {
			docs = append(docs, doc)
		}
		return nil
	})
	if err != nil {
		problems = append(problems, err)
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].Path < docs[j].Path })
	sort.Slice(problems, func(i, j int) bool { return problems[i].Error() < problems[j].Error() })
	return docs, problems
}

// PayloadPath resolves an optional attachment relative to its note, for both
// existing item/payload bundles and topic docs. No guessed paths.
func PayloadPath(cfg *config.Instance, doc *document.Document) (string, error) {
	path := doc.Path
	if doc.Metadata.Payload != "" {
		rel := doc.Metadata.Payload
		if filepath.IsAbs(rel) || strings.Contains(rel, "\\") {
			return "", errors.New("inbox attachment must be a note-relative path inside Inbox")
		}
		for _, part := range strings.Split(rel, "/") {
			if part == "." || part == "" {
				return "", errors.New("inbox attachment path contains an invalid component")
			}
		}
		path = filepath.Join(filepath.Dir(doc.Path), filepath.FromSlash(rel))
		if path == doc.Path {
			return "", errors.New("omit payload for a self-contained inbox note")
		}
	}
	if err := fsutil.EnsureNoSymlinkPath(cfg.Root, path); err != nil {
		return "", err
	}
	if err := vault.EnsureInside(cfg.InboxDir(), path); err != nil {
		return "", err
	}
	return path, nil
}

// DuplicateIDError reports two Inbox notes that claim the same id.
type DuplicateIDError struct {
	ID, First, Second string
}

func (e *DuplicateIDError) Error() string {
	return fmt.Sprintf("duplicate inbox id %s: %s and %s", e.ID, e.First, e.Second)
}

func Show(cfg *config.Instance, id string) (*document.Document, error) {
	if !document.ValidID("inbox", id) {
		return nil, errors.New("invalid inbox id")
	}
	docs, problems := List(cfg, "")
	for _, problem := range problems {
		var duplicate *DuplicateIDError
		if errors.As(problem, &duplicate) && duplicate.ID == id {
			return nil, problem
		}
	}
	for _, doc := range docs {
		if doc.Metadata.ID == id {
			path, err := PayloadPath(cfg, doc)
			if err != nil {
				return nil, err
			}
			if err := checkRegular(path, cfg.Security.MaxInputBytes); err != nil {
				return nil, err
			}
			doc.PayloadPath = path
			return doc, nil
		}
	}
	if len(problems) > 0 {
		// An unreadable note may be the one asked for; report both facts.
		return nil, fmt.Errorf("inbox %s: %w (%d unreadable file(s), first: %w)", id, os.ErrNotExist, len(problems), problems[0])
	}
	return nil, os.ErrNotExist
}

func Clean(cfg *config.Instance, opts CleanOptions) (*CleanResult, error) {
	if err := vault.EnsureSafeManagedPaths(cfg); err != nil {
		return nil, err
	}
	if opts.Processed && len(opts.IDs) != 0 {
		return nil, errors.New("explicit inbox ids and --processed cannot be combined")
	}
	if !opts.Processed && len(opts.IDs) == 0 {
		return nil, errors.New("explicit inbox ids or --processed is required")
	}
	if !opts.DryRun && !opts.Yes {
		return nil, errors.New("inbox clean requires --yes")
	}
	var lock *vault.Lock
	var err error
	if !opts.DryRun {
		lock, err = vault.AcquireWrite(cfg, 5*time.Second)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
	}
	docs, problems := List(cfg, "")
	if len(problems) > 0 {
		return nil, problems[0]
	}
	byID := map[string]*document.Document{}
	for _, doc := range docs {
		byID[doc.Metadata.ID] = doc
	}
	ids := append([]string(nil), opts.IDs...)
	if opts.Processed {
		for id, doc := range byID {
			if doc.Metadata.Status == "processed" {
				ids = append(ids, id)
			}
		}
	}
	sort.Strings(ids)
	ids = unique(ids)
	paths := []string{}
	files := []string{}
	for _, id := range ids {
		if !document.ValidID("inbox", id) {
			return nil, fmt.Errorf("invalid inbox id %q", id)
		}
		doc := byID[id]
		if doc == nil {
			return nil, fmt.Errorf("inbox %s: %w", id, os.ErrNotExist)
		}
		if err := fsutil.EnsureNoSymlinkPath(cfg.Root, doc.Path); err != nil {
			return nil, err
		}
		if err := vault.EnsureInside(cfg.InboxDir(), doc.Path); err != nil {
			return nil, err
		}
		if err := fsutil.EnsureSingleLink(doc.Path); err != nil {
			return nil, err
		}
		// Attachments may be shared or manually edited. Cleaning a note never
		// recursively removes its directory or follows its attachment references.
		rel, _ := filepath.Rel(cfg.Root, doc.Path)
		paths = append(paths, filepath.ToSlash(rel))
		files = append(files, doc.Path)
	}

	sort.Strings(paths)
	result := &CleanResult{IDs: ids, Paths: paths, DryRun: opts.DryRun}
	if opts.DryRun || len(ids) == 0 {
		return result, nil
	}
	trash, err := stagingDir(cfg, "inbox-clean-")
	if err != nil {
		return nil, err
	}
	moved := []string{}
	for i, file := range files {
		target := filepath.Join(trash, ids[i])
		if err := os.Rename(file, target); err != nil {
			for j := len(moved) - 1; j >= 0; j-- {
				_ = os.Rename(filepath.Join(trash, moved[j]), files[j])
			}
			return nil, err
		}
		moved = append(moved, ids[i])
	}
	if err := os.RemoveAll(trash); err != nil {
		return nil, err
	}
	result.Deleted = len(ids)
	return result, nil
}

// stagingDir creates a private same-filesystem directory for staged renames.
func stagingDir(cfg *config.Instance, prefix string) (string, error) {
	if err := fsutil.EnsureNoSymlinkPath(cfg.Root, cfg.RuntimeDir()); err != nil {
		return "", err
	}
	if err := os.MkdirAll(cfg.RuntimeDir(), 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(cfg.RuntimeDir(), prefix)
}

// checkRegular rejects symlinks, non-regular files, hardlinks, and oversized files.
func checkRegular(path string, limit int64) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("input is not a regular non-symlink file: %s", path)
	}
	if err := fsutil.EnsureSingleLink(path); err != nil {
		return err
	}
	if info.Size() > limit {
		return fmt.Errorf("input exceeds %d byte limit: %s", limit, path)
	}
	return nil
}

func readRegularLimited(path string, limit int64, rejectHardlink bool) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("input is not a regular non-symlink file: %s", path)
	}
	if rejectHardlink {
		if err := fsutil.EnsureSingleLink(path); err != nil {
			return nil, err
		}
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("input exceeds %d byte limit: %s", limit, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readLimited(f, limit)
}

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("input exceeds %d byte limit", limit)
	}
	return data, nil
}

func firstHeading(body []byte) string {
	for _, line := range strings.Split(string(document.NormalizeMarkdownBody(body)), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "# "))
		}
	}
	return ""
}

func unique(items []string) []string {
	out := items[:0]
	for _, item := range items {
		if len(out) == 0 || out[len(out)-1] != item {
			out = append(out, item)
		}
	}
	return out
}
