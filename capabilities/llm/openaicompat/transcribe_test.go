package openaicompat_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"tealprint/capabilities/llm/openaicompat"
	"tealprint/internal/llm"
)

// F9 (U3): the recording goes as a file to /audio/transcriptions.
func TestTranscribe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" || r.Header.Get("Authorization") != "Bearer oa-key" {
			t.Errorf("path %s auth %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		if r.FormValue("model") != "whisper-1" {
			t.Errorf("model %q", r.FormValue("model"))
		}
		f, h, err := r.FormFile("file")
		if err != nil {
			t.Fatal(err)
		}
		audio, _ := io.ReadAll(f)
		if h.Filename != "speech.webm" || string(audio) != "RIFF..." {
			t.Errorf("file %q %q", h.Filename, audio)
		}
		w.Write([]byte(`{"text":" 加一個登入頁 "}`))
	}))
	defer srv.Close()

	got, err := openaicompat.New().Transcribe(context.Background(), llm.Config{BaseURL: srv.URL + "/v1", APIKey: "oa-key"}, []byte("RIFF..."), "audio/webm;codecs=opus")
	if err != nil || got != "加一個登入頁" {
		t.Fatalf("got %q %v", got, err)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"no such model"}`, http.StatusNotFound)
	}))
	defer bad.Close()
	if _, err := openaicompat.New().Transcribe(context.Background(), llm.Config{BaseURL: bad.URL, APIKey: "k"}, []byte("x"), "audio/webm"); err == nil {
		t.Fatal("a failed transcription is an error")
	}
}
