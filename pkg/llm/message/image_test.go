package message_test

import (
	"strings"
	"testing"

	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/roles"
)

func TestToolImagesFollowCompleteBatch(t *testing.T) {
	first := message.Images{{Data: []byte("first")}}
	second := message.Images{{Data: []byte("second")}, {Data: []byte("third")}}
	history := message.Messages{
		assistantWithCalls(50, makeCall("a", nil), makeCall("b", nil), makeCall("c", nil)),
		{Role: roles.Tool, ToolCallID: "call-a", Content: "left", Images: first},
		{Role: roles.Tool, ToolCallID: "call-b", Content: "right", Images: second},
		{Role: roles.Tool, ToolCallID: "call-c", Content: "plain"},
		{Role: roles.Assistant, Content: "seen"},
		{Role: roles.User, Content: "question", Images: first},
	}
	got := history.WithToolImages(true)
	if len(got) != 7 || got[3].ToolCallID != "call-c" || len(got[1].Images) != 0 || !got[4].IsUser() ||
		len(got[4].Images) != 3 || string(got[4].Images[1].Data) != "second" || !strings.Contains(got[4].Content, "call-b") ||
		got[5].Content != "seen" || len(got[6].Images) != 1 {
		t.Fatalf("incorrect wire order: %+v", got)
	}
	text := history.WithToolImages(false)
	if len(text) != 6 || len(text[1].Images) != 0 || !strings.Contains(text[1].Content, "unavailable") || len(text[5].Images) != 1 {
		t.Fatal("text-only fallback lost the user attachment or included tool images")
	}
	unread := history[:4].PruneToolResults(0, 100, fakeEstimate)
	pruned := history.PruneToolResults(0, 100, fakeEstimate)
	if len(unread[1].Images) != 1 || len(pruned[1].Images) != 0 || len(pruned[2].Images) != 0 ||
		len(history[1].Images) != 1 || len(pruned.WithToolImages(true)) != len(history) {
		t.Fatal("incorrect attachment lifetime")
	}
}
