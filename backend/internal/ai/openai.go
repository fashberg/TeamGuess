package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// openAICompat speaks the Chat Completions API (OpenAI, Azure OpenAI, Ollama, vLLM, LM Studio).
type openAICompat struct {
	base         string
	key          string
	model        string
	azure        bool
	apiVersion   string
	strictSchema bool // json_schema response format (local servers: json_object only)
}

var httpClient = &http.Client{Timeout: 120 * time.Second}

func (p *openAICompat) Complete(ctx context.Context, req Request) (Response, error) {
	var content []map[string]any
	for _, img := range req.Images {
		content = append(content, map[string]any{"type": "image_url", "image_url": map[string]any{
			"url": "data:" + img.MediaType + ";base64," + base64.StdEncoding.EncodeToString(img.Data)}})
	}
	content = append(content, map[string]any{"type": "text", "text": req.Prompt})

	messages := []map[string]any{}
	if req.System != "" {
		messages = append(messages, map[string]any{"role": "system", "content": req.System})
	}
	messages = append(messages, map[string]any{"role": "user", "content": content})

	body := map[string]any{"messages": messages}
	if !p.azure {
		body["model"] = p.model
	}
	if req.Schema != nil {
		if p.strictSchema {
			body["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{
				"name": firstNonEmpty(req.SchemaName, "result"), "schema": req.Schema, "strict": true}}
		} else {
			body["response_format"] = map[string]any{"type": "json_object"}
		}
	}
	raw, _ := json.Marshal(body)

	url := strings.TrimRight(p.base, "/") + "/chat/completions"
	if p.azure {
		url += "?api-version=" + p.apiVersion
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return Response{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.key != "" {
		if p.azure {
			httpReq.Header.Set("api-key", p.key)
		} else {
			httpReq.Header.Set("Authorization", "Bearer "+p.key)
		}
	}
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return Response{}, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return Response{}, fmt.Errorf("KI-API %d: %s", resp.StatusCode, truncate(string(respBody), 500))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
				Refusal string `json:"refusal"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return Response{}, err
	}
	if len(out.Choices) == 0 {
		return Response{}, fmt.Errorf("KI-API: leere Antwort")
	}
	c := out.Choices[0]
	if c.Message.Refusal != "" || c.FinishReason == "content_filter" {
		return Response{Refused: true}, nil
	}
	return Response{Text: c.Message.Content}, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
