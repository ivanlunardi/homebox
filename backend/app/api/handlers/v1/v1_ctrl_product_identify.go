package v1

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

const (
	// The client downsizes the photo before sending it, so a few MiB is plenty.
	identifyMaxBodyBytes     = 8 << 20
	identifyMaxResponseBytes = 1 << 20
	identifyMaxNameRunes     = 255
	identifyMaxDescRunes     = 1000
	identifyMaxQuantity      = 1000
	identifyMaxItems         = 20
	// A box side under 3% of the photo is a misplaced box more often than a tiny object.
	identifyMinBoxSide = 30
)

// No SSRF guard here: unlike barcode image URLs, the endpoint comes from the
// administrator's config and usually lives on the local network.
var identifyHTTPClient = &http.Client{}

var identifyAllowedImages = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
}

type ImageIdentifyRequest struct {
	// Image is a data URI (data:image/jpeg;base64,...) of the photo to identify.
	Image string `json:"image" validate:"required"`
	// Language is the BCP 47 tag the answer should be written in, e.g. "it" or "en-US".
	Language string `json:"language"`
}

type ImageIdentifyResult struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Quantity is how many copies of the object the model counted, always 1..identifyMaxQuantity.
	// Treat it as a guess: small models often miss one or two in a crowded photo.
	Quantity int `json:"quantity"`
}

// Small local models answer empty too often when offered an easy way out, so the
// prompt insists on at least a generic name.
const identifySystemPrompt = `You name the main object in a photo for a home inventory app.
Answer ONLY with a JSON object, no other text:
{"name": "<short name of the main object, include brand and model if clearly visible>", "description": "<one or two sentences describing the object>", "quantity": <how many copies of that same object are visible, as an integer>}
Always name the main object, even if you only know its generic kind (e.g. "Banana", "Cordless drill").
Count only identical copies of the main object; ignore packaging, cables and other objects.
Answer {"name": "", "description": "", "quantity": 0} only if the photo shows no recognizable object at all.`

type ImageIdentifyListResult struct {
	// Items holds one entry per distinct kind of object, at most identifyMaxItems.
	Items []ImageIdentifyListItem `json:"items"`
}

type ImageIdentifyListItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Quantity    int    `json:"quantity"`
	// Box is where the object is in the photo, as [x1, y1, x2, y2] relative to the
	// image on a 0-1000 scale (0,0 top-left). Omitted when the model gave no usable box.
	Box []int `json:"box,omitempty"`
}

// Tested on photos of 1 to 3 objects: without the "background" and "parts" rules the
// model lists hands, desk mats and a drill's battery as separate objects.
const identifyListSystemPrompt = `You list the objects in a photo for a home inventory app.
Answer ONLY with a JSON array, no other text:
[{"name": "<short name, include brand and model if clearly visible>", "description": "<one sentence>", "quantity": <how many identical copies are visible, as an integer>, "bbox_2d": [x1, y1, x2, y2]}]
bbox_2d is the box around the object (around all its copies), in coordinates relative to the image from 0 to 1000, with 0,0 the top-left corner.
Rules:
- One entry per distinct kind of object a person would store or own; identical copies share one entry with their quantity.
- Do not list people, hands, body parts, furniture, walls, floors, tables, mats or other background.
- Do not split one object into its parts (a drill with its battery is one entry).
- If there is only one object, the array has one entry.
- Answer [] only if the photo shows no recognizable object at all.`

// HandleProductIdentifyAllFromImage godoc
//
//	@Summary	List every object in a photo with name, description and quantity using an AI vision model
//	@Tags		Items
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		ImageIdentifyRequest	true	"Photo to identify"
//	@Success	200		{object}	ImageIdentifyListResult
//	@Router		/v1/products/identify-all-from-image [POST]
//	@Security	Bearer
func (ctrl *V1Controller) HandleProductIdentifyAllFromImage(conf config.AIConf) errchain.HandlerFunc {
	return identifyHandler(conf, true)
}

// HandleProductIdentifyFromImage godoc
//
//	@Summary	Suggest a name and description for an object from a photo using an AI vision model
//	@Tags		Items
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		ImageIdentifyRequest	true	"Photo to identify"
//	@Success	200		{object}	ImageIdentifyResult
//	@Router		/v1/products/identify-from-image [POST]
//	@Security	Bearer
func (ctrl *V1Controller) HandleProductIdentifyFromImage(conf config.AIConf) errchain.HandlerFunc {
	return identifyHandler(conf, false)
}

func identifyHandler(conf config.AIConf, list bool) errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		if !conf.Enabled || conf.Endpoint == "" || conf.Model == "" {
			return validate.NewRequestError(errors.New("AI identification is not configured"), http.StatusServiceUnavailable)
		}

		r.Body = http.MaxBytesReader(w, r.Body, identifyMaxBodyBytes)
		var req ImageIdentifyRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return validate.NewRequestError(err, http.StatusBadRequest)
		}

		dataURI, err := checkImageDataURI(req.Image)
		if err != nil {
			return validate.NewRequestError(err, http.StatusBadRequest)
		}

		language := languageName(req.Language)

		// Local models on CPU can take well over web.write_timeout.
		allowSlowResponse(w, r)

		ctx, cancel := context.WithTimeout(r.Context(), conf.Timeout)
		defer cancel()

		systemPrompt, userText := identifySystemPrompt, "Identify this object. Write name and description in "+language+"."
		if list {
			systemPrompt, userText = identifyListSystemPrompt, "List the objects. Write name and description in "+language+"."
		}

		content, err := askVisionModel(ctx, conf, dataURI, systemPrompt, userText)
		var result any
		if err == nil {
			if list {
				var items []ImageIdentifyListItem
				items, err = parseIdentifyList(content)
				result = ImageIdentifyListResult{Items: items}
			} else {
				result, err = parseIdentifyAnswer(content)
			}
		}
		if err != nil {
			log.Error().Err(err).Msg("AI image identification failed")
			return validate.NewRequestError(errors.New("AI model request failed"), http.StatusBadGateway)
		}

		return server.JSON(w, http.StatusOK, result)
	}
}

// languageName turns a BCP 47 tag into its English name ("it" -> "Italian"):
// small quantized models misread bare tags and answer in a random language.
// The name comes from a fixed table, so client input never reaches the prompt.
func languageName(tag string) string {
	t, err := language.Parse(tag)
	if err != nil {
		return "English"
	}
	if name := display.English.Languages().Name(t); name != "" {
		return name
	}
	return "English"
}

// checkImageDataURI verifies that s is a base64 data URI holding one of the
// allowed image types, checking the actual bytes rather than the declared type.
func checkImageDataURI(s string) (string, error) {
	meta, payload, ok := strings.Cut(s, ",")
	if !ok || !strings.HasPrefix(meta, "data:") || !strings.HasSuffix(meta, ";base64") {
		return "", errors.New("image must be a base64 data URI")
	}

	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", errors.New("image is not valid base64")
	}

	mime := http.DetectContentType(raw)
	if !identifyAllowedImages[mime] {
		return "", fmt.Errorf("unsupported image type: %s", mime)
	}

	return "data:" + mime + ";base64," + payload, nil
}

type chatCompletionResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// askVisionModel sends the prompts, plus the photo when dataURI is not empty, and returns
// the model's raw answer.
func askVisionModel(ctx context.Context, conf config.AIConf, dataURI, systemPrompt, userText string) (string, error) {
	var userContent any = userText
	if dataURI != "" {
		userContent = []any{
			map[string]any{"type": "text", "text": userText},
			map[string]any{"type": "image_url", "image_url": map[string]string{"url": dataURI}},
		}
	}
	body, err := json.Marshal(map[string]any{
		"model":       conf.Model,
		"temperature": 0.2,
		// A list of identifyMaxItems objects needs well over the ~100 tokens of a single answer.
		"max_tokens": 1500,
		"messages": []any{
			map[string]any{"role": "system", "content": systemPrompt},
			map[string]any{"role": "user", "content": userContent},
		},
	})
	if err != nil {
		return "", err
	}

	endpoint := strings.TrimRight(conf.Endpoint, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if conf.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+conf.APIKey)
	}

	resp, err := identifyHTTPClient.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("model endpoint returned %d: %s", resp.StatusCode, snippet)
	}

	var completion chatCompletionResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, identifyMaxResponseBytes)).Decode(&completion); err != nil {
		return "", fmt.Errorf("decoding model response: %w", err)
	}
	if len(completion.Choices) == 0 {
		return "", errors.New("model response has no choices")
	}

	content := completion.Choices[0].Message.Content
	log.Debug().Int("image_bytes", base64.StdEncoding.DecodedLen(len(dataURI))).Str("answer", truncateRunes(content, 500)).Msg("AI model answer")
	return content, nil
}

// identifyAnswer is one object as the model writes it. Quantity is decoded loosely:
// a bad count must not throw away a good name.
type identifyAnswer struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Quantity    any    `json:"quantity"`
	Box         any    `json:"bbox_2d"`
}

func (a identifyAnswer) clean() ImageIdentifyResult {
	return ImageIdentifyResult{
		Name:        truncateRunes(strings.TrimSpace(a.Name), identifyMaxNameRunes),
		Description: truncateRunes(strings.TrimSpace(a.Description), identifyMaxDescRunes),
		Quantity:    parseQuantity(a.Quantity),
	}
}

// parseIdentifyAnswer extracts the JSON object from the model's answer. Models
// often wrap it in a ```json fence or add a sentence around it.
func parseIdentifyAnswer(content string) (ImageIdentifyResult, error) {
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start < 0 || end < start {
		return ImageIdentifyResult{}, fmt.Errorf("no JSON object in model answer: %q", truncateRunes(content, 200))
	}

	var answer identifyAnswer
	if err := json.Unmarshal([]byte(content[start:end+1]), &answer); err != nil {
		return ImageIdentifyResult{}, fmt.Errorf("invalid JSON in model answer: %w", err)
	}
	return answer.clean(), nil
}

// parseIdentifyList extracts the JSON array of objects from the model's answer, dropping
// unnamed entries and keeping at most identifyMaxItems. A lone object is accepted as a
// one-entry list, since small models sometimes forget the brackets.
func parseIdentifyList(content string) ([]ImageIdentifyListItem, error) {
	var answers []identifyAnswer

	// The "[" of a bbox_2d inside a lone object must not count as the list start.
	start := strings.Index(content, "[")
	if obj := strings.Index(content, "{"); start < 0 || (obj >= 0 && obj < start) {
		objEnd := strings.LastIndex(content, "}")
		if obj < 0 || objEnd < obj {
			return nil, fmt.Errorf("no JSON in model answer: %q", truncateRunes(content, 200))
		}
		var one identifyAnswer
		if err := json.Unmarshal([]byte(content[obj:objEnd+1]), &one); err != nil {
			return nil, fmt.Errorf("invalid JSON in model answer: %w", err)
		}
		answers = []identifyAnswer{one}
	} else {
		end := strings.LastIndex(content, "]")
		if end < start {
			return nil, fmt.Errorf("unterminated JSON array in model answer: %q", truncateRunes(content, 200))
		}
		if err := json.Unmarshal([]byte(content[start:end+1]), &answers); err != nil {
			return nil, fmt.Errorf("invalid JSON in model answer: %w", err)
		}
	}

	items := []ImageIdentifyListItem{}
	for _, a := range answers {
		r := a.clean()
		if r.Name == "" {
			continue
		}
		items = append(items, ImageIdentifyListItem{Name: r.Name, Description: r.Description, Quantity: r.Quantity, Box: parseBox(a.Box)})
		if len(items) == identifyMaxItems {
			break
		}
	}
	return items, nil
}

// parseBox accepts [x1, y1, x2, y2] on the 0-1000 scale and returns nil for anything else,
// including boxes too small to crop to something recognizable.
func parseBox(v any) []int {
	raw, ok := v.([]any)
	if !ok || len(raw) != 4 {
		return nil
	}
	box := make([]int, 4)
	for i, c := range raw {
		f, ok := c.(float64)
		if !ok || f < 0 || f > 1000 {
			return nil
		}
		box[i] = int(math.Round(f))
	}
	if box[2]-box[0] < identifyMinBoxSide || box[3]-box[1] < identifyMinBoxSide {
		return nil
	}
	return box
}

// parseQuantity accepts 5, 5.0 or "5" and falls back to 1 for anything else or out of range.
func parseQuantity(v any) int {
	var q float64
	switch t := v.(type) {
	case float64:
		q = t
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(t))
		if err != nil {
			return 1
		}
		q = float64(n)
	default:
		return 1
	}
	if q < 1 || q > identifyMaxQuantity || q != math.Trunc(q) {
		return 1
	}
	return int(q)
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
