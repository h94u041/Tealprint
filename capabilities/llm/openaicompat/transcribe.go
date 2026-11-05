package openaicompat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"tealprint/internal/llm"
)

// Speech to text (F9): POST /audio/transcriptions, as OpenAI and the services
// that copy it (Groq, local Whisper servers) take it.

// transcribeModel is the speech model when none is routed: what the service
// at base is known to have.
func transcribeModel(base string) string {
	if strings.Contains(base, "groq.com") {
		return "whisper-large-v3-turbo"
	}
	return "whisper-1"
}

// extension names the recording's file by its type; services read the type from it.
func extension(mimeType string) string {
	t, _, _ := strings.Cut(mimeType, ";")
	switch strings.TrimSpace(t) {
	case "audio/ogg":
		return "ogg"
	case "audio/mp4", "audio/m4a", "audio/x-m4a":
		return "m4a"
	case "audio/mpeg":
		return "mp3"
	case "audio/wav", "audio/x-wav":
		return "wav"
	default:
		return "webm"
	}
}

// Transcribe implements llm.Transcriber.
func (p *Provider) Transcribe(ctx context.Context, cfg llm.Config, audio []byte, mimeType string) (string, error) {
	base := strings.TrimSuffix(cfg.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	model := cfg.Model
	if model == "" {
		model = transcribeModel(base)
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if err := w.WriteField("model", model); err != nil {
		return "", err
	}
	if err := w.WriteField("response_format", "json"); err != nil {
		return "", err
	}
	f, err := w.CreateFormFile("file", "speech."+extension(mimeType))
	if err != nil {
		return "", err
	}
	if _, err := f.Write(audio); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/audio/transcriptions", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("openai-compatible: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode/100 != 2 {
		msg := strings.TrimSpace(string(data))
		if f := llm.HTTPFailure(resp.StatusCode, msg); f != nil {
			return "", fmt.Errorf("%w (%d): %s", f, resp.StatusCode, msg)
		}
		return "", fmt.Errorf("openai-compatible: transcription %d: %s", resp.StatusCode, msg)
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", fmt.Errorf("openai-compatible: bad transcription: %w", err)
	}
	return strings.TrimSpace(out.Text), nil
}
