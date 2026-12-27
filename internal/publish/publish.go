// Package publish writes human-confirmed drafts into Knowledge.
//
// A dry run returns the exact content or diff for review. A real run preflights
// every draft, then writes each target atomically, keeping the previous version
// of an updated file under the runtime history directory.
package publish

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"llm-wiki/internal/config"
	"llm-wiki/internal/document"
	"llm-wiki/internal/fsutil"
	"llm-wiki/internal/governance"
	"llm-wiki/internal/inbox"
	"llm-wiki/internal/vault"
)

// ErrInvalidDraft marks preflight failures; nothing has been written.
var ErrInvalidDraft = errors.New("invalid publish draft")

type Options struct {
	Drafts []string
	DryRun bool
	Now    time.Time
}

type Attachment struct {
	InboxID string `json:"inbox_id"`
	From    string `json:"from"`
	Path    string `json:"path"`
}

type Item struct {
	Draft       string       `json:"draft"`
	Operation   string       `json:"operation"`
	KnowledgeID string       `json:"knowledge_id"`
	Path        string       `json:"path"`
	Content     string       `json:"content,omitempty"`
	Diff        string       `json:"diff,omitempty"`
	InboxIDs    []string     `json:"inbox_ids"`
	Attachments []Attachment `json:"attachments"`
	History     string       `json:"history,omitempty"`
	Warnings    []string     `json:"warnings"`
	Written     bool         `json:"written"`

	target    string
	data      []byte
	old       []byte
	newInbox  []string
	assetData [][]byte
}

type Result struct {
	DryRun         bool     `json:"dry_run"`
	Items          []*Item  `json:"items"`
	ProcessedInbox []string `json:"processed_inbox"`
}

func Publish(cfg *config.Instance, opts Options) (*Result, error) {
	if len(opts.Drafts) == 0 {
		return nil, fmt.Errorf("%w: at least one draft is required", ErrInvalidDraft)
	}
	if err := vault.EnsureSafeManagedPaths(cfg); err != nil {
		return nil, err
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if !opts.DryRun {
		lock, err := vault.AcquireWrite(cfg, 5*time.Second)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
	}
	policy, err := governance.Load(cfg)
	if err != nil {
		return nil, err
	}
	p := &planner{cfg: cfg, now: opts.Now, byID: map[string][]*document.Document{}}
	if err := p.scanKnowledge(); err != nil {
		return nil, err
	}

	result := &Result{DryRun: opts.DryRun, Items: []*Item{}, ProcessedInbox: []string{}}
	docs := make([]*document.Document, 0, len(opts.Drafts))
	seenDrafts := map[string]bool{}
	seenIDs := map[string]bool{}
	for _, draft := range opts.Drafts {
		abs, err := filepath.Abs(draft)
		if err != nil {
			return nil, err
		}
		if seenDrafts[abs] {
			return nil, fmt.Errorf("%w: draft %s is listed more than once", ErrInvalidDraft, draft)
		}
		seenDrafts[abs] = true
		item, doc, err := p.prepare(draft, abs)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrInvalidDraft, draft, err)
		}
		if seenIDs[item.KnowledgeID] {
			return nil, fmt.Errorf("%w: knowledge %s is targeted by more than one draft", ErrInvalidDraft, item.KnowledgeID)
		}
		seenIDs[item.KnowledgeID] = true
		result.Items = append(result.Items, item)
		docs = append(docs, doc)
	}

	known := map[string]*document.Document{}
	for id, matches := range p.byID {
		known[id] = matches[0]
	}
	for _, doc := range docs {
		known[doc.Metadata.ID] = doc
	}
	for i, item := range result.Items {
		item.Warnings = policy.Check(docs[i], known, opts.Now)
		if item.Warnings == nil {
			item.Warnings = []string{}
		}
	}
	if opts.DryRun {
		for _, item := range result.Items {
			if item.Operation == "create" {
				item.Content = string(item.data)
			} else {
				item.Diff = unifiedDiff(item.Path, item.old, item.data)
			}
		}
		return result, nil
	}

	for _, item := range result.Items {
		if err := p.write(item); err != nil {
			return result, fmt.Errorf("write %s: %w", item.Draft, err)
		}
		item.Written = true
	}
	processed, err := p.markInbox(result.Items)
	result.ProcessedInbox = processed
	if err != nil {
		return result, fmt.Errorf("knowledge was written but inbox status was not updated: %w", err)
	}
	return result, nil
}

type planner struct {
	cfg   *config.Instance
	now   time.Time
	byID  map[string][]*document.Document
	inbox map[string]*document.Document
}

// scanKnowledge indexes readable Knowledge by ID. Unreadable files cannot be
// update targets and do not block publishing other documents.
func (p *planner) scanKnowledge() error {
	if _, err := os.Stat(p.cfg.KnowledgeDir()); err != nil {
		return err
	}
	docs, _ := document.ScanMarkdown(p.cfg.KnowledgeDir())
	for _, doc := range docs {
		if document.ValidID("know", doc.Metadata.ID) {
			p.byID[doc.Metadata.ID] = append(p.byID[doc.Metadata.ID], doc)
		}
	}
	return nil
}

func (p *planner) inboxDocs() map[string]*document.Document {
	if p.inbox == nil {
		p.inbox = map[string]*document.Document{}
		docs, _ := inbox.List(p.cfg, "")
		for _, doc := range docs {
			p.inbox[doc.Metadata.ID] = doc
		}
	}
	return p.inbox
}

func (p *planner) prepare(draft, abs string) (*Item, *document.Document, error) {
	for _, managed := range []string{p.cfg.KnowledgeDir(), p.cfg.RuntimeDir()} {
		if inside(managed, abs) {
			return nil, nil, errors.New("draft must be outside knowledge/ and the runtime directory")
		}
	}
	raw, err := readRegular(abs, document.MaxMarkdownBytes)
	if err != nil {
		return nil, nil, err
	}
	meta, body, err := document.Parse(raw)
	if errors.Is(err, document.ErrFrontmatterRequired) {
		return nil, nil, errors.New("draft requires YAML frontmatter with title and type")
	}
	if err != nil {
		return nil, nil, err
	}
	nowText := p.now.Format(time.RFC3339)
	item := &Item{Draft: draft, InboxIDs: []string{}, Attachments: []Attachment{}}
	var existing *document.Document
	if meta.ID == "" {
		item.Operation = "create"
		if meta.ID, err = document.NewID("know", p.now); err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(meta.Title) == "" {
			meta.Title = firstHeading(body)
		}
		meta.PublishedAt = nowText
	} else {
		item.Operation = "update"
		if !document.ValidID("know", meta.ID) {
			return nil, nil, fmt.Errorf("id %q is not a knowledge id", meta.ID)
		}
		matches := p.byID[meta.ID]
		switch len(matches) {
		case 0:
			return nil, nil, fmt.Errorf("knowledge %s does not exist; remove id to create a new document", meta.ID)
		case 1:
			existing = matches[0]
		default:
			return nil, nil, fmt.Errorf("knowledge id %s is duplicated: %s and %s", meta.ID, matches[0].Path, matches[1].Path)
		}
		if item.old, err = readRegular(existing.Path, document.MaxMarkdownBytes); err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(meta.Title) == "" {
			meta.Title = existing.Metadata.Title
		}
		if meta.Type == "" {
			meta.Type = existing.Metadata.Type
		}
		meta.PublishedAt = existing.Metadata.PublishedAt
		if meta.PublishedAt == "" {
			meta.PublishedAt = nowText
		}
	}
	meta.UpdatedAt = nowText
	item.KnowledgeID = meta.ID

	doc := &document.Document{Metadata: meta, Body: body}
	if err := doc.Validate("knowledge"); err != nil {
		return nil, nil, err
	}
	if existing != nil {
		doc.Path = existing.Path
	} else {
		doc.Path = filepath.FromSlash(document.KnowledgePath(p.cfg.KnowledgeDir(), meta))
		if err := fsutil.EnsureNoSymlinkPath(p.cfg.Root, doc.Path); err != nil {
			return nil, nil, err
		}
		if _, err := os.Lstat(doc.Path); err == nil {
			return nil, nil, fmt.Errorf("knowledge target already exists: %s", doc.Path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, nil, err
		}
	}
	item.target = doc.Path
	item.Path = p.rel(doc.Path)

	// CLI-owned lists: keep what the stored file had, add what the draft declares.
	var previousInbox, previousAttachments []string
	if existing != nil {
		previousInbox, previousAttachments = existing.Metadata.InboxIDs, existing.Metadata.Attachments
	}
	known := map[string]bool{}
	for _, id := range previousInbox {
		known[id] = true
	}
	for _, id := range uniqueSorted(meta.InboxIDs) {
		if known[id] {
			continue
		}
		if !document.ValidID("inbox", id) {
			return nil, nil, fmt.Errorf("inbox_ids value %q is not an inbox id", id)
		}
		if p.inboxDocs()[id] == nil {
			return nil, nil, fmt.Errorf("inbox %s does not exist", id)
		}
		item.newInbox = append(item.newInbox, id)
	}
	doc.Metadata.InboxIDs = uniqueSorted(append(append([]string(nil), previousInbox...), item.newInbox...))
	attachments := append([]string(nil), previousAttachments...)
	assetsDir := strings.TrimSuffix(filepath.Base(doc.Path), filepath.Ext(doc.Path)) + ".assets"
	for _, id := range item.newInbox {
		source := p.inboxDocs()[id]
		if source.Metadata.Payload == "" {
			continue
		}
		from, err := inbox.PayloadPath(p.cfg, source)
		if err != nil {
			return nil, nil, fmt.Errorf("inbox %s attachment: %w", id, err)
		}
		data, err := readRegular(from, p.cfg.Security.MaxInputBytes)
		if err != nil {
			return nil, nil, fmt.Errorf("inbox %s attachment: %w", id, err)
		}
		local := filepath.ToSlash(filepath.Join(assetsDir, id, filepath.Base(from)))
		target := filepath.Join(filepath.Dir(doc.Path), filepath.FromSlash(local))
		if err := fsutil.EnsureNoSymlinkPath(p.cfg.Root, target); err != nil {
			return nil, nil, err
		}
		attachments = append(attachments, local)
		item.Attachments = append(item.Attachments, Attachment{InboxID: id, From: p.rel(from), Path: p.rel(target)})
		item.assetData = append(item.assetData, data)
	}
	doc.Metadata.Attachments = uniqueSorted(attachments)
	item.InboxIDs = append(item.InboxIDs, doc.Metadata.InboxIDs...)

	if item.data, err = document.Render(doc.Metadata, doc.Body); err != nil {
		return nil, nil, err
	}
	if len(item.data) > document.MaxMarkdownBytes {
		return nil, nil, errors.New("rendered knowledge exceeds Markdown size limit")
	}
	return item, doc, nil
}

func (p *planner) write(item *Item) error {
	for i, attachment := range item.Attachments {
		target := filepath.Join(p.cfg.Root, filepath.FromSlash(attachment.Path))
		if err := fsutil.EnsureNoSymlinkPath(p.cfg.Root, target); err != nil {
			return err
		}
		if err := fsutil.AtomicWrite(target, item.assetData[i], 0o600); err != nil {
			return err
		}
	}
	if item.Operation == "update" {
		history, err := p.historyPath(item.KnowledgeID)
		if err != nil {
			return err
		}
		if err := fsutil.AtomicWrite(history, item.old, 0o600); err != nil {
			return err
		}
		item.History = p.rel(history)
	}
	if err := fsutil.EnsureNoSymlinkPath(p.cfg.Root, item.target); err != nil {
		return err
	}
	return fsutil.AtomicWrite(item.target, item.data, 0o600)
}

func (p *planner) historyPath(id string) (string, error) {
	dir := filepath.Join(p.cfg.RuntimeDir(), "history", id)
	if err := fsutil.EnsureNoSymlinkPath(p.cfg.Root, dir); err != nil {
		return "", err
	}
	stamp := p.now.UTC().Format("20060102T150405Z")
	for n := 0; ; n++ {
		name := stamp + ".md"
		if n > 0 {
			name = fmt.Sprintf("%s-%d.md", stamp, n)
		}
		path := filepath.Join(dir, name)
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return path, nil
		} else if err != nil {
			return "", err
		}
	}
}

func (p *planner) markInbox(items []*Item) ([]string, error) {
	byInbox := map[string][]string{}
	for _, item := range items {
		for _, id := range item.newInbox {
			byInbox[id] = append(byInbox[id], item.KnowledgeID)
		}
	}
	ids := make([]string, 0, len(byInbox))
	for id := range byInbox {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	paths := []string{}
	for _, id := range ids {
		doc := p.inboxDocs()[id]
		doc.Metadata.Status = "processed"
		doc.Metadata.ProcessedAt = p.now.Format(time.RFC3339)
		doc.Metadata.KnowledgeIDs = uniqueSorted(append(doc.Metadata.KnowledgeIDs, byInbox[id]...))
		data, err := document.Render(doc.Metadata, doc.Body)
		if err != nil {
			return paths, err
		}
		if err := fsutil.EnsureNoSymlinkPath(p.cfg.Root, doc.Path); err != nil {
			return paths, err
		}
		if err := fsutil.AtomicWrite(doc.Path, data, 0o600); err != nil {
			return paths, err
		}
		paths = append(paths, p.rel(doc.Path))
	}
	return paths, nil
}

func (p *planner) rel(path string) string {
	rel, err := filepath.Rel(p.cfg.Root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

func readRegular(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular non-symlink file: %s", path)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("file exceeds %d byte limit: %s", limit, path)
	}
	if err := fsutil.EnsureSingleLink(path); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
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

func uniqueSorted(items []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item != "" && !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	sort.Strings(out)
	return out
}
