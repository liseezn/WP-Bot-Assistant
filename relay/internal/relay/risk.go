package relay

// RiskLevel 是操作对公开内容的影响等级（重构文档 §8.1）。
type RiskLevel int

const (
	// RiskL0 只读，不改变站点状态。
	RiskL0 RiskLevel = iota
	// RiskL1 低风险写：草稿、未公开媒体等可撤销操作。
	RiskL1
	// RiskL2 影响公开内容：修改已发布文章/插图/SEO/评论公开状态，需要确认。
	RiskL2
	// RiskL3 高风险：删除、批量操作等，必须显式确认。
	RiskL3
)

func (r RiskLevel) String() string {
	switch r {
	case RiskL0:
		return "L0"
	case RiskL1:
		return "L1"
	case RiskL2:
		return "L2"
	default:
		return "L3"
	}
}

// RequiresConfirmation 表示该风险等级必须经过服务端确认。
func (r RiskLevel) RequiresConfirmation() bool {
	return r >= RiskL2
}

// riskOf 按动作类型与目标对象当前状态判定风险等级。
//
// 「草稿上的写」是 L1（可直接执行）；「已发布内容上的同类写」升级为 L2（必须确认）。
func riskOf(actionType, targetStatus string) RiskLevel {
	published := targetStatus == "publish" || targetStatus == "future" || targetStatus == "private"
	switch actionType {
	case "post.list", "post.get", "comment.list", "site.list", "seo.get", "media.list":
		return RiskL0
	case "post.create":
		return RiskL1
	case "media.upload":
		// 上传会写入媒体库并可能被后续文章引用，按对外可见处理（需确认）。
		return RiskL2
	case "post.update", "post.attach_image", "post.set_seo":
		if published {
			return RiskL2
		}
		return RiskL1
	case "post.publish", "post.schedule", "comment.approve", "comment.spam", "comment.reply":
		return RiskL2
	case "post.trash", "comment.trash", "post.batch_delete", "post.batch_publish":
		return RiskL3
	default:
		return RiskL2
	}
}

// needsConfirmationFor 是 riskOf 的便捷封装（给具体文章对象用）。
func needsConfirmationFor(actionType, targetStatus string) bool {
	return riskOf(actionType, targetStatus).RequiresConfirmation()
}
