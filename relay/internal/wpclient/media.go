package wpclient

import (
	"context"
	"encoding/base64"
	"encoding/json"
)

// UploadMediaParams 是上传媒体附件的入参。
type UploadMediaParams struct {
	Filename   string
	MimeType   string
	DataBase64 string
	AltText    string
}

// Media 是附件上传结果。
type Media struct {
	ID       int64  `json:"id"`
	URL      string `json:"url"`
	MimeType string `json:"mime_type"`
	Size     int    `json:"size"`
	Filename string `json:"filename"`
}

// UploadMedia 调用 POST /media 上传 base64 图片并返回附件信息。
func (c *Client) UploadMedia(ctx context.Context, params UploadMediaParams, idempotencyKey string) (Media, error) {
	var out Media
	payload, err := json.Marshal(map[string]string{
		"filename":    params.Filename,
		"mime_type":   params.MimeType,
		"data_base64": base64.StdEncoding.EncodeToString([]byte(params.DataBase64)),
		"alt_text":    params.AltText,
	})
	if err != nil {
		return Media{}, &Error{Code: CodeSiteResponseInvalid, Message: "encode media payload", Retryable: false, Cause: err}
	}
	if _, err := c.postJSON(ctx, c.endpoint("media"), payload, idempotencyKey, &out); err != nil {
		return Media{}, err
	}
	return out, nil
}
