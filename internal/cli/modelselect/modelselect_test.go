package modelselect

import "testing"

func TestSelectSkipsNonChatModels(t *testing.T) {
	models := []string{
		"text-embedding-3-large", "gpt-4o-tts", "whisper-1", "audio-transcribe",
		"speech-model", "gpt-image-1", "dall-e-3", "omni-moderation", "cohere-rerank-v3",
		"chat-general",
	}
	if got := Select(models); got != "chat-general" {
		t.Fatalf("Select()=%q", got)
	}
	if got := Select(models[:len(models)-1]); got != "" {
		t.Fatalf("Select(non-chat only)=%q", got)
	}
}
