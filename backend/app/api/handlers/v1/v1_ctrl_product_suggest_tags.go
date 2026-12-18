package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

const (
	tagSuggestMaxBodyBytes = 256 << 10
	// Twenty items at five tags each still fits the model's max_tokens with room to spare.
	tagSuggestMaxItems        = 20
	tagSuggestMaxExistingTags = 500
	tagSuggestMaxTagsPerItem  = 5
	tagSuggestMaxTagRunes     = 50
	// The first sentences say what an item is; the rest only makes the prompt longer.
	tagSuggestMaxDescRunes = 300
)

type TagSuggestRequest struct {
	Items []TagSuggestItem `json:"items" validate:"required"`
	// Tags are the names of the tags that already exist; the model reuses them where it can.
	Tags []string `json:"tags"`
	// Language is the BCP 47 tag new tag names should be written in, e.g. "it" or "en-US".
	Language string `json:"language"`
}

type TagSuggestItem struct {
	ID          string `json:"id"          validate:"required"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type TagSuggestResult struct {
	Items []TagSuggestResultItem `json:"items"`
}

type TagSuggestResultItem struct {
	ID string `json:"id"`
	// Tags holds at most tagSuggestMaxTagsPerItem names. A name matching an existing tag
	// (ignoring case) is returned with that tag's exact spelling.
	Tags []string `json:"tags"`
}

const tagSuggestSystemPrompt = `You tag items for a home inventory app.
The user sends the existing tags and a list of numbered items, both as JSON.
Answer ONLY with a JSON array, no other text:
[{"n": <item number>, "tags": ["<tag>", ...]}]
Rules:
- At most 5 tags per item, fewer is fine.
- Reuse existing tags whenever one fits, copied exactly as written.
- Create a new tag only when no existing tag fits. New tags are short (one or two words) general categories, like a room, a use or a material, never the item's own name.
- Prefer tags that several items can share.`

// HandleProductSuggestTags godoc
//
//	@Summary	Suggest up to 5 tags per item from its name and description using an AI model, reusing existing tags
//	@Tags		Items
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		TagSuggestRequest	true	"Items to tag and existing tag names"
//	@Success	200		{object}	TagSuggestResult
//	@Router		/v1/products/suggest-tags [POST]
//	@Security	Bearer
func (ctrl *V1Controller) HandleProductSuggestTags(conf config.AIConf) errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		if !conf.Enabled || conf.Endpoint == "" || conf.Model == "" {
			return validate.NewRequestError(errors.New("AI identification is not configured"), http.StatusServiceUnavailable)
		}

		r.Body = http.MaxBytesReader(w, r.Body, tagSuggestMaxBodyBytes)
		var req TagSuggestRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return validate.NewRequestError(err, http.StatusBadRequest)
		}
		if len(req.Items) == 0 || len(req.Items) > tagSuggestMaxItems {
			return validate.NewRequestError(fmt.Errorf("send 1 to %d items", tagSuggestMaxItems), http.StatusBadRequest)
		}
		if len(req.Tags) > tagSuggestMaxExistingTags {
			req.Tags = req.Tags[:tagSuggestMaxExistingTags]
		}

		allowSlowResponse(w, r)

		ctx, cancel := context.WithTimeout(r.Context(), conf.Timeout)
		defer cancel()

		result, err := suggestTags(ctx, conf, req)
		if err != nil {
			log.Error().Err(err).Msg("AI tag suggestion failed")
			return validate.NewRequestError(errors.New("AI model request failed"), http.StatusBadGateway)
		}
		return server.JSON(w, http.StatusOK, result)
	}
}

func suggestTags(ctx context.Context, conf config.AIConf, req TagSuggestRequest) (TagSuggestResult, error) {
	// Items and tags go in as JSON so their text stays data, whatever it contains.
	type promptItem struct {
		N           int    `json:"n"`
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	items := make([]promptItem, len(req.Items))
	for i, it := range req.Items {
		items[i] = promptItem{
			N:           i + 1,
			Name:        truncateRunes(strings.TrimSpace(it.Name), identifyMaxNameRunes),
			Description: truncateRunes(strings.TrimSpace(it.Description), tagSuggestMaxDescRunes),
		}
	}
	existing := make([]string, 0, len(req.Tags))
	for _, tag := range req.Tags {
		if tag = truncateRunes(strings.TrimSpace(tag), identifyMaxNameRunes); tag != "" {
			existing = append(existing, tag)
		}
	}
	tagsJSON, err := json.Marshal(existing)
	if err != nil {
		return TagSuggestResult{}, err
	}
	itemsJSON, err := json.Marshal(items)
	if err != nil {
		return TagSuggestResult{}, err
	}

	userText := "Existing tags: " + string(tagsJSON) + "\nItems: " + string(itemsJSON) +
		"\nWrite new tags in " + languageName(req.Language) + "."
	content, err := askVisionModel(ctx, conf, "", tagSuggestSystemPrompt, userText)
	if err != nil {
		return TagSuggestResult{}, err
	}
	return parseTagSuggestions(content, req.Items, existing)
}

// parseTagSuggestions maps the model's numbered answer back to item ids, keeping at most
// tagSuggestMaxTagsPerItem distinct tags per item and spelling reused tags as they exist.
// Items the model skipped get no entry.
func parseTagSuggestions(content string, items []TagSuggestItem, existing []string) (TagSuggestResult, error) {
	start := strings.Index(content, "[")
	end := strings.LastIndex(content, "]")
	if start < 0 || end < start {
		return TagSuggestResult{}, fmt.Errorf("no JSON array in model answer: %q", truncateRunes(content, 200))
	}
	var answers []struct {
		N    any   `json:"n"`
		Tags []any `json:"tags"`
	}
	if err := json.Unmarshal([]byte(content[start:end+1]), &answers); err != nil {
		return TagSuggestResult{}, fmt.Errorf("invalid JSON in model answer: %w", err)
	}

	known := make(map[string]string, len(existing))
	for _, tag := range existing {
		known[strings.ToLower(tag)] = tag
	}

	result := TagSuggestResult{Items: []TagSuggestResultItem{}}
	done := make(map[int]bool)
	for _, a := range answers {
		n := itemNumber(a.N)
		if n < 1 || n > len(items) || done[n] {
			continue
		}
		done[n] = true

		tags := []string{}
		seen := make(map[string]bool)
		for _, raw := range a.Tags {
			s, ok := raw.(string)
			s = truncateRunes(strings.TrimSpace(s), tagSuggestMaxTagRunes)
			key := strings.ToLower(s)
			if !ok || s == "" || seen[key] {
				continue
			}
			seen[key] = true
			if existingName, ok := known[key]; ok {
				s = existingName
			}
			tags = append(tags, s)
			if len(tags) == tagSuggestMaxTagsPerItem {
				break
			}
		}
		if len(tags) > 0 {
			result.Items = append(result.Items, TagSuggestResultItem{ID: items[n-1].ID, Tags: tags})
		}
	}
	return result, nil
}

// itemNumber accepts 3, 3.0 or "3"; anything else is 0.
func itemNumber(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	}
	return 0
}
