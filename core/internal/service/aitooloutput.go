package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/ypanel/core/internal/model"
	"gorm.io/gorm/clause"
)

func (s *AIService) persistAIToolOutput(ctx context.Context, name, masked string) (string, string) {
	if len(masked) <= toolOutputTrunc {
		return masked, ""
	}
	ident, _ := ctx.Value(aiRunContextKey{}).(aiRunIdentity)
	if ident.ConversationID == 0 || s.dataDir == "" {
		return masked, ""
	}
	if len(masked) > aiAttachmentLimit {
		end := aiAttachmentLimit - 100
		for !utf8.RuneStart(masked[end]) {
			end--
		}
		masked = masked[:end] + "\n[输出超过 20MB，已截断]"
	}
	preview := truncText(masked, toolOutputTrunc)
	a, err := s.UploadChatAttachment(ctx, "tool-"+name+".txt", strings.NewReader(masked))
	if err != nil {
		return preview + "\n[结果文件保存失败，仅保留预览]", ""
	}
	if err = s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.AIAttachmentRef{AttachmentID: a.ID, ConversationID: ident.ConversationID}).Error; err != nil {
		return preview + "\n[结果文件关联失败，仅保留预览]", ""
	}
	return preview, a.ID
}
