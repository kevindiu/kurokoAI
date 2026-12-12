package llm

import "strings"

const (
	thinkOpenTag  = "<think>"
	thinkCloseTag = "</think>"
)

// ThinkSplitter incrementally separates <think>...</think> reasoning blocks from visible answer text
// during token streaming (supporting DeepSeek-R1, Qwen3, Ollama, and OpenRouter reasoning models).
type ThinkSplitter struct {
	inThink bool
	pending string
}

// Feed consumes the next streamed text chunk and emits separated (textDelta, reasoningDelta).
func (ts *ThinkSplitter) Feed(chunk string) (textOut, thinkOut string) {
	ts.pending += chunk
	var textB, thinkB strings.Builder

	for len(ts.pending) > 0 {
		if !ts.inThink {
			idx := strings.Index(ts.pending, thinkOpenTag)
			if idx >= 0 {
				textB.WriteString(ts.pending[:idx])
				ts.pending = ts.pending[idx+len(thinkOpenTag):]
				ts.inThink = true
				continue
			}
			// Keep potential partial "<think>" prefix buffered
			keep := partialSuffixLen(ts.pending, thinkOpenTag)
			textB.WriteString(ts.pending[:len(ts.pending)-keep])
			ts.pending = ts.pending[len(ts.pending)-keep:]
			break
		}

		idx := strings.Index(ts.pending, thinkCloseTag)
		if idx >= 0 {
			thinkB.WriteString(ts.pending[:idx])
			ts.pending = ts.pending[idx+len(thinkCloseTag):]
			ts.inThink = false
			continue
		}
		// Keep potential partial "</think>" prefix buffered
		keep := partialSuffixLen(ts.pending, thinkCloseTag)
		thinkB.WriteString(ts.pending[:len(ts.pending)-keep])
		ts.pending = ts.pending[len(ts.pending)-keep:]
		break
	}

	return textB.String(), thinkB.String()
}

// Flush drains any remaining buffered characters at stream end.
func (ts *ThinkSplitter) Flush() (textOut, thinkOut string) {
	rem := ts.pending
	ts.pending = ""
	if ts.inThink {
		return "", rem
	}
	return rem, ""
}

// SplitThinkTags extracts all <think>...</think> blocks from a complete string, returning (reasoning, cleanText).
func SplitThinkTags(raw string) (string, string) {
	var ts ThinkSplitter
	t1, r1 := ts.Feed(raw)
	t2, r2 := ts.Flush()
	return strings.TrimSpace(r1 + r2), strings.TrimSpace(t1 + t2)
}

func partialSuffixLen(s, tag string) int {
	maxCheck := len(tag) - 1
	if len(s) < maxCheck {
		maxCheck = len(s)
	}
	for n := maxCheck; n > 0; n-- {
		if strings.HasSuffix(s, tag[:n]) {
			return n
		}
	}
	return 0
}
