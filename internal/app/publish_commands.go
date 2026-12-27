package app

import (
	"errors"

	"github.com/spf13/cobra"

	indexstore "llm-wiki/internal/index"
	"llm-wiki/internal/publish"
	"llm-wiki/internal/vault"
)

type publishCommandResult struct {
	*publish.Result
	Index *indexstore.UpdateResult `json:"index,omitempty"`
}

func newPublishCommand(rt *Runtime) *cobra.Command {
	return &cobra.Command{
		Use:   "publish <draft.md>...",
		Args:  cobra.MinimumNArgs(1),
		Short: "Preview drafts with --dry-run, then write human-confirmed drafts into knowledge",
		RunE: func(_ *cobra.Command, args []string) error {
			cfg, ref, err := resolveWiki(rt)
			if err != nil {
				return err
			}
			result, err := publish.Publish(cfg, publish.Options{Drafts: args, DryRun: rt.DryRun})
			if err != nil {
				if errors.Is(err, vault.ErrLocked) {
					return E("WIKI_LOCKED", "wiki is locked by another writer", ExitLock, err)
				}
				if errors.Is(err, publish.ErrInvalidDraft) {
					return E("PUBLISH_DRAFT_INVALID", "draft was rejected; nothing was written", ExitValidation, err)
				}
				appErr := E("PUBLISH_FAILED", "publish stopped before every draft was written", ExitIO, err)
				if result != nil {
					appErr.Details["items"] = result.Items
					appErr.Details["processed_inbox"] = result.ProcessedInbox
				}
				return appErr
			}
			warnings := []string{}
			for _, item := range result.Items {
				for _, warning := range item.Warnings {
					warnings = append(warnings, item.Draft+": "+warning)
				}
			}
			commandResult := &publishCommandResult{Result: result}
			if rt.DryRun {
				return rt.Success("publish", ref, commandResult, warnings, nil)
			}
			files := []string{}
			for _, item := range result.Items {
				files = append(files, item.Path)
				for _, attachment := range item.Attachments {
					files = append(files, attachment.Path)
				}
				if item.History != "" {
					files = append(files, item.History)
				}
			}
			files = append(files, result.ProcessedInbox...)
			indexResult, indexErr := indexstore.Update(cfg, false)
			if indexErr != nil {
				warnings = append(warnings, "knowledge was written but the index was not updated: "+indexErr.Error())
			} else {
				commandResult.Index = indexResult
				warnings = append(warnings, indexResult.Warnings...)
				files = append(files, indexstore.RelPath(cfg))
			}
			return rt.Success("publish", ref, commandResult, warnings, files)
		},
	}
}
