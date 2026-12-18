package v1

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

func TestParseTagSuggestions(t *testing.T) {
	items := []TagSuggestItem{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	existing := []string{"Attrezzi", "Cucina"}

	content := "Ecco:\n```json\n[" +
		`{"n": 1, "tags": ["attrezzi", "Elettrico", "ATTREZZI", "", 7, "Garage", "Fai da te", "Batteria", "Extra"]},` +
		`{"n": "2", "tags": ["Cucina"]},` +
		`{"n": 9, "tags": ["Fuori"]},` +
		`{"n": 1, "tags": ["Doppione"]},` +
		`{"n": 3, "tags": []}` +
		"]\n```"
	res, err := parseTagSuggestions(content, items, existing)
	require.NoError(t, err)
	assert.Equal(t, []TagSuggestResultItem{
		// Reused tag takes the existing spelling; duplicates, blanks and non-strings are dropped; capped at 5.
		{ID: "a", Tags: []string{"Attrezzi", "Elettrico", "Garage", "Fai da te", "Batteria"}},
		{ID: "b", Tags: []string{"Cucina"}},
	}, res.Items)

	_, err = parseTagSuggestions("no idea", items, existing)
	require.Error(t, err)
}

func TestHandleProductSuggestTags(t *testing.T) {
	var gotBody map[string]any
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"[{\"n\":1,\"tags\":[\"utensili\",\"Garage\"]}]"}}]}`))
	}))
	defer model.Close()

	conf := config.AIConf{Enabled: true, Endpoint: model.URL, Model: "m", Timeout: 5 * time.Second}
	body, _ := json.Marshal(TagSuggestRequest{
		Items:    []TagSuggestItem{{ID: "item-1", Name: "Trapano", Description: "Un trapano."}},
		Tags:     []string{"Utensili"},
		Language: "it",
	})
	rec := httptest.NewRecorder()
	err := (&V1Controller{}).HandleProductSuggestTags(conf)(rec, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body)))
	require.NoError(t, err)

	var res TagSuggestResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Equal(t, []TagSuggestResultItem{{ID: "item-1", Tags: []string{"Utensili", "Garage"}}}, res.Items)

	// Text only: the user message is a plain string, with the items and tags as JSON.
	prompt := fmt.Sprint(gotBody["messages"])
	assert.Contains(t, prompt, `Existing tags: ["Utensili"]`)
	assert.Contains(t, prompt, `"name":"Trapano"`)
	assert.Contains(t, prompt, "in Italian.")
	assert.NotContains(t, prompt, "image_url")
}

func TestHandleProductSuggestTagsErrors(t *testing.T) {
	conf := config.AIConf{Enabled: true, Endpoint: "http://127.0.0.1:1", Model: "m", Timeout: time.Second}
	tooMany := `{"items":[` + strings.Repeat(`{"id":"x"},`, tagSuggestMaxItems) + `{"id":"x"}]}`
	tests := []struct {
		name string
		conf config.AIConf
		body string
	}{
		{"disabled", config.AIConf{}, `{"items":[{"id":"x"}]}`},
		{"no items", conf, `{"items":[]}`},
		{"too many items", conf, tooMany},
		{"model unreachable", conf, `{"items":[{"id":"x","name":"Trapano"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := (&V1Controller{}).HandleProductSuggestTags(tt.conf)(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body)))
			require.Error(t, err)
		})
	}
}
