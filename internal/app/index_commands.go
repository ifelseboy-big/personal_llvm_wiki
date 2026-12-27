package app

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"llm-wiki/internal/config"
	"llm-wiki/internal/document"
	"llm-wiki/internal/governance"
	indexstore "llm-wiki/internal/index"
	"llm-wiki/internal/vault"
)

type queryEvidence struct {
	indexstore.Candidate
	Lifecycle governance.LifecycleAssessment `json:"lifecycle"`
}

func newIndexCommand(rt *Runtime) *cobra.Command {
	cmd := &cobra.Command{Use: "index", Short: "Inspect and rebuild the disposable SQLite search index"}
	cmd.AddCommand(&cobra.Command{
		Use: "status", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, ref, err := resolveWiki(rt)
			if err != nil {
				return err
			}
			status, err := indexstore.GetStatus(cfg)
			if err != nil {
				return E("INDEX_STATUS_FAILED", "cannot inspect index", ExitIndex, err)
			}
			return rt.Success("index.status", ref, status, nil, nil)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "update", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, ref, err := resolveWiki(rt)
			if err != nil {
				return err
			}
			result, err := indexstore.Update(cfg, rt.DryRun)
			if err != nil {
				return indexError("INDEX_UPDATE_FAILED", "cannot update index from files", err)
			}
			files := []string{}
			if !rt.DryRun {
				files = append(files, indexstore.RelPath(cfg))
			}
			return rt.Success("index.update", ref, result, result.Warnings, files)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "rebuild", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, ref, err := resolveWiki(rt)
			if err != nil {
				return err
			}
			if rt.DryRun {
				preview, err := indexstore.Update(cfg, true)
				if err != nil {
					return indexError("INDEX_REBUILD_FAILED", "cannot rebuild index from files", err)
				}
				return rt.Success("index.rebuild", ref, map[string]any{"dry_run": true, "mode": "full", "validation": preview}, preview.Warnings, nil)
			}
			result, err := indexstore.Rebuild(cfg)
			if err != nil {
				return indexError("INDEX_REBUILD_FAILED", "cannot rebuild index from files", err)
			}
			return rt.Success("index.rebuild", ref, map[string]any{"mode": "full", "result": result}, result.Warnings, []string{indexstore.RelPath(cfg)})
		},
	})
	return cmd
}

func indexError(code, message string, err error) error {
	if errors.Is(err, vault.ErrLocked) {
		return E("WIKI_LOCKED", "wiki is locked by another writer", ExitLock, err)
	}
	return E(code, message, ExitIndex, err)
}

// refreshIndex synchronizes the index before a read and loads the content pack
// used to assess lifecycle state.
func refreshIndex(cfg *config.Instance) (*governance.Policy, []string, error) {
	policy, err := governance.Load(cfg)
	if err != nil {
		return nil, nil, E("CONTENT_PACK_INVALID", "cannot load the content pack", ExitValidation, err)
	}
	_, warnings, err := indexstore.Refresh(cfg)
	if err != nil {
		return nil, nil, indexError("INDEX_UPDATE_FAILED", "cannot refresh index from knowledge files", err)
	}
	return policy, warnings, nil
}

func newQueryCommand(rt *Runtime) *cobra.Command {
	var limit int
	var includeInactive bool
	cmd := &cobra.Command{
		Use: "query <question>", Args: cobra.ExactArgs(1),
		Short: "Retrieve knowledge evidence without generating an answer",
		RunE: func(_ *cobra.Command, args []string) error {
			cfg, ref, err := resolveWiki(rt)
			if err != nil {
				return err
			}
			policy, warnings, err := refreshIndex(cfg)
			if err != nil {
				return err
			}
			now := time.Now()
			result, err := indexstore.Search(cfg, args[0], indexstore.SearchOptions{Limit: limit, IncludeInactive: includeInactive, Now: now})
			if errors.Is(err, indexstore.ErrNoSearchTerms) {
				return E("QUERY_INVALID", "query contains no searchable terms", ExitValidation, err)
			}
			if err != nil {
				return E("QUERY_FAILED", "cannot query index", ExitIndex, err)
			}
			evidence := make([]queryEvidence, 0, len(result.Candidates))
			assessed := map[string]bool{}
			for _, candidate := range result.Candidates {
				lifecycle := policy.Lifecycle(candidate.Metadata, now)
				if !assessed[candidate.KnowledgeID] {
					assessed[candidate.KnowledgeID] = true
					warnings = append(warnings, lifecycle.Warnings...)
				}
				evidence = append(evidence, queryEvidence{Candidate: candidate, Lifecycle: lifecycle})
			}
			return rt.Success("query", ref, map[string]any{
				"query": args[0], "normalized_query": result.NormalizedQuery,
				"retrieval_modes": result.RetrievalModes,
				"evidence":        evidence, "count": len(evidence),
				"answer_generated": false, "facts_from": "knowledge_markdown",
			}, warnings, nil)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 8, "maximum evidence chunks")
	cmd.Flags().BoolVar(&includeInactive, "include-inactive", false, "include knowledge marked inactive by the content pack")
	return cmd
}

func newListCommand(rt *Runtime) *cobra.Command {
	var includeInactive bool
	cmd := &cobra.Command{
		Use: "list", Args: cobra.NoArgs,
		Short: "List the knowledge catalog: id, title, type, aliases, and content-pack properties",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, ref, err := resolveWiki(rt)
			if err != nil {
				return err
			}
			_, warnings, err := refreshIndex(cfg)
			if err != nil {
				return err
			}
			entries, err := indexstore.List(cfg, includeInactive, time.Now())
			if err != nil {
				return E("LIST_FAILED", "cannot list knowledge", ExitIndex, err)
			}
			return rt.Success("list", ref, map[string]any{"items": entries, "count": len(entries), "include_inactive": includeInactive}, warnings, nil)
		},
	}
	cmd.Flags().BoolVar(&includeInactive, "include-inactive", false, "include knowledge marked inactive by the content pack")
	return cmd
}

func newShowCommand(rt *Runtime) *cobra.Command {
	return &cobra.Command{
		Use: "show <knowledge-id>", Args: cobra.ExactArgs(1), Short: "Show a knowledge file and its metadata",
		RunE: func(_ *cobra.Command, args []string) error {
			cfg, ref, err := resolveWiki(rt)
			if err != nil {
				return err
			}
			policy, err := governance.Load(cfg)
			if err != nil {
				return E("CONTENT_PACK_INVALID", "cannot load the content pack", ExitValidation, err)
			}
			doc, err := document.FindByID(cfg.KnowledgeDir(), args[0])
			if errors.Is(err, os.ErrNotExist) {
				return E("KNOWLEDGE_NOT_FOUND", "knowledge not found", ExitNotFound, err)
			}
			if err != nil {
				return E("KNOWLEDGE_READ_FAILED", "cannot read knowledge", ExitIO, err)
			}
			lifecycle := policy.Lifecycle(doc.Metadata, time.Now())
			rel, _ := filepath.Rel(cfg.Root, doc.Path)
			return rt.Success("show", ref, map[string]any{
				"path": filepath.ToSlash(rel), "metadata": doc.Metadata, "body": string(doc.Body),
				"facts_from": "knowledge_markdown", "lifecycle": lifecycle,
			}, lifecycle.Warnings, nil)
		},
	}
}
