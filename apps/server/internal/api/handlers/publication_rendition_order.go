package handlers

import (
	"context"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/publicationauth"
	renditionservice "github.com/openpost/backend/internal/services/renditions"
	"github.com/uptrace/bun"
)

func renditionUpsertPositionsTx(ctx context.Context, tx bun.Tx, publicationID string, inputs []RenditionInput, accounts map[string]models.SocialAccount) (map[renditionservice.TargetIdentity]int, error) {
	var existing []models.Rendition
	if err := tx.NewSelect().Model(&existing).Where("publication_id = ?", publicationID).Order("position ASC", "id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	positions := make(map[renditionservice.TargetIdentity]int, len(inputs))
	next := 0
	for _, rendition := range existing {
		if rendition.Position >= next {
			next = rendition.Position + 1
		}
		account, available := accounts[rendition.SocialAccountID]
		if !available {
			continue
		}
		identity := renditionservice.NewTargetIdentity(rendition.SocialAccountID, publicationauth.RenditionTargetKey(rendition, account))
		positions[identity] = rendition.Position
	}
	for _, input := range inputs {
		target, err := normalizeRenditionTargetKey(accounts[input.SocialAccountID], input.TargetKey, input.Settings)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		identity := renditionservice.NewTargetIdentity(input.SocialAccountID, target)
		if _, exists := positions[identity]; exists {
			continue
		}
		positions[identity] = next
		next++
	}
	return positions, nil
}

// replaceableRenditionInputsTx leaves out the destinations a post is already
// published on, and the others that keep their rows. An edit changes what
// still has to go out. It must not turn a published destination into a new
// one, which would be sent again. The positions keep the order the author gave
// all of them, and the IDs name the rows that stay.
func replaceableRenditionInputsTx(
	ctx context.Context,
	tx bun.Tx,
	publicationID string,
	inputs []RenditionInput,
	accounts map[string]models.SocialAccount,
	stays stayingDestinations,
) ([]RenditionInput, map[renditionservice.TargetIdentity]int, []string, error) {
	var kept []models.Rendition
	if err := tx.NewSelect().Model(&kept).Where("publication_id = ?", publicationID).Scan(ctx); err != nil {
		return nil, nil, nil, err
	}
	kept = slices.DeleteFunc(kept, func(rendition models.Rendition) bool {
		return rendition.Status != models.RenditionStatusPublished && !stays.keeps(rendition)
	})
	if len(kept) == 0 {
		return inputs, nil, nil, nil
	}
	out := make(map[renditionservice.TargetIdentity]string, len(kept))
	for _, rendition := range kept {
		target := publicationauth.RenditionTargetKey(rendition, accounts[rendition.SocialAccountID])
		out[renditionservice.NewTargetIdentity(rendition.SocialAccountID, target)] = rendition.ID
	}
	var keptIDs []string
	left := make([]RenditionInput, 0, len(inputs))
	positions := make(map[renditionservice.TargetIdentity]int, len(inputs))
	for index, input := range inputs {
		target, err := normalizeRenditionTargetKey(accounts[input.SocialAccountID], input.TargetKey, input.Settings)
		if err != nil {
			return nil, nil, nil, huma.Error400BadRequest(err.Error())
		}
		identity := renditionservice.NewTargetIdentity(input.SocialAccountID, target)
		if id, done := out[identity]; done {
			keptIDs = append(keptIDs, id)
			continue
		}
		positions[identity] = index
		left = append(left, input)
	}
	return left, positions, keptIDs, nil
}
