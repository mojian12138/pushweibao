package httpapi

import (
	"context"
	"fmt"
	"strings"

	"maintenance-reminder/internal/push"
)

// testPushTarget describes where a test push actually went: which token and
// channel carried it, and which accounts of the rule were consulted. The
// test dialogs show this next to the result, so a test that silently fell
// back to the global token is visible instead of being mistaken for a test
// of the chosen one.
type testPushTarget struct {
	Channel        string   `json:"channel"`
	TokenName      string   `json:"token_name"`
	Receiver       string   `json:"receiver"`
	Recipients     []string `json:"recipients"`
	RecipientsText string   `json:"recipients_text"`
}

func (s *Server) describeTestPushTarget(ctx context.Context, token push.Token, targets []string) testPushTarget {
	defaults := s.pushDefaults(ctx)
	channel := firstNonEmpty(token.Channel, defaults["channel"], "wechat")
	name := strings.TrimSpace(token.Name)
	if name == "" {
		if token.ID > 0 {
			name = "未命名令牌"
		} else {
			name = "全局默认令牌"
		}
	}
	receiver := name
	if token.Kind == push.KindGroup && strings.TrimSpace(token.TopicCode) != "" {
		receiver = fmt.Sprintf("%s（群组编码 %s）", name, token.TopicCode)
	}
	recips := append([]string{}, targets...)
	text := "全部启用账号"
	if len(recips) > 0 {
		text = strings.Join(recips, "、")
	}
	return testPushTarget{
		Channel:        channel,
		TokenName:      name,
		Receiver:       receiver,
		Recipients:     recips,
		RecipientsText: text,
	}
}

// testPushResult builds the response body of a successful test push. The
// existing sent/msg_id fields stay, and the target fields are added so the
// dialog can show the real receiver.
func testPushResult(msgID string, target testPushTarget) map[string]any {
	return map[string]any{
		"sent":            true,
		"msg_id":          msgID,
		"channel":         target.Channel,
		"token_name":      target.TokenName,
		"receiver":        target.Receiver,
		"recipients":      target.Recipients,
		"recipients_text": target.RecipientsText,
	}
}
