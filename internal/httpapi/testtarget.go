package httpapi

import (
	"context"
	"fmt"
	"strings"
	"time"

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

// recordTestPush writes a strategy test push into notification_outbox, so
// that the "查看推送记录" dialog lists the messages sent while testing the
// strategy, linked to the strategy like a scheduled message. A successful
// test is stored as sent (it is not delivered twice by the worker); a failed
// test is stored as failed with its error so it can be retried from the
// records dialog. It returns the new row id, or 0 when the row could not be
// written.
func (s *Server) recordTestPush(ctx context.Context, strategyID int64, strategyName, trigger string, token push.Token, recipient, title, content, format, msgID string, sendErr error) int64 {
	defaults := s.pushDefaults(ctx)
	channel := firstNonEmpty(token.Channel, defaults["channel"], "wechat")
	tokenName := strings.TrimSpace(token.Name)
	if tokenName == "" {
		if token.ID > 0 {
			tokenName = "未命名令牌"
		} else {
			tokenName = "全局默认令牌"
		}
	}
	topic := ""
	if token.Kind == push.KindGroup {
		topic = token.TopicCode
	}
	if strings.TrimSpace(trigger) == "" {
		trigger = "测试推送"
	}
	format = firstNonEmpty(format, token.Template, defaults["template"], "markdown")
	status := "sent"
	lastError := ""
	if sendErr != nil {
		status = "failed"
		lastError = sendErr.Error()
	}
	key := fmt.Sprintf("test:%d:%d", strategyID, time.Now().UnixNano())
	res, err := s.db.ExecContext(ctx, `INSERT INTO notification_outbox(dedupe_key,project_name,strategy_name,trigger_point,channel,recipient,title,message,status,attempts,next_attempt,last_error,created_at,sent_at,token_id,token_name,channel_detail,msg_id,format,strategy_id)
		VALUES(?,?,?,?,?,?,?,?,?,1,CURRENT_TIMESTAMP,?,CURRENT_TIMESTAMP,CASE WHEN ?='sent' THEN CURRENT_TIMESTAMP ELSE '' END,?,?,?,?,?,?)`,
		key, "", strategyName, trigger, channel, recipient, title, content, status, lastError, status, nullableTestID(token.ID), tokenName, topic, msgID, format, nullableTestID(strategyID))
	if err != nil {
		return 0
	}
	id, _ := res.LastInsertId()
	return id
}

func nullableTestID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}
