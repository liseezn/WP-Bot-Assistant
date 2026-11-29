package relay

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"strings"
)

type commandKind int

const (
	cmdUnknown commandKind = iota
	cmdHelp
	cmdSite
	cmdDrafts
	cmdPost
	cmdCapabilities
	cmdWriteBlocked
)

type command struct {
	kind   commandKind
	postID int64
}

// parseCommand 解析固定命令。Phase 2 不接 AI（AI 编排属于 Phase 3），
// 先用确定性命令保证「消息 → 查询 → 回复」闭环可测试。
func parseCommand(text string) command {
	normalized := strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	lower := strings.ToLower(normalized)

	switch lower {
	case "", "帮助", "help", "?", "？":
		return command{kind: cmdHelp}
	case "站点", "站点信息", "site":
		return command{kind: cmdSite}
	case "草稿", "草稿列表", "列出草稿", "drafts":
		return command{kind: cmdDrafts}
	case "能力", "权限", "capabilities":
		return command{kind: cmdCapabilities}
	}

	for _, prefix := range []string{"文章", "post"} {
		if !strings.HasPrefix(lower, prefix) {
			continue
		}
		rest := strings.TrimSpace(lower[len(prefix):])
		rest = strings.TrimPrefix(rest, "#")
		if rest == "" {
			continue
		}
		id, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || id <= 0 {
			return command{kind: cmdUnknown}
		}
		return command{kind: cmdPost, postID: id}
	}

	for _, prefix := range []string{"发布", "删除", "更新", "修改", "批准", "垃圾"} {
		if strings.HasPrefix(lower, prefix) {
			return command{kind: cmdWriteBlocked}
		}
	}
	return command{kind: cmdUnknown}
}

// newRequestID 生成 `req_` + 32 位小写十六进制，格式与 docs/api-reference.md 1.3 节一致。
func newRequestID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// crypto/rand 失败属于不可恢复的环境问题；退回时间无关的常量会破坏可追踪性，
		// 这里保留 panic 由上层恢复，确保不会分配可预测的 request_id。
		panic("relay: crypto/rand unavailable: " + err.Error())
	}
	return "req_" + hex.EncodeToString(buf[:])
}
