package webhookclient

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schema"
	"go.laravel.com/web"
)

// Attachment keeps file content separate from ordinary payload fields. []byte
// serializes as base64. Names and paths are untrusted metadata, never destinations.
type Attachment struct {
	OriginalName string `json:"originalName"`
	MIMEType     string `json:"mimeType"`
	Size         int64  `json:"size"`
	Error        int    `json:"error"`
	Path         string `json:"path"`
	Content      []byte `json:"content"`
}

func AttachmentFromUpload(upload *web.Upload) (Attachment, error) {
	file, err := upload.Open()
	if err != nil {
		return Attachment{}, err
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil {
		return Attachment{}, err
	}
	return Attachment{OriginalName: upload.Name, MIMEType: upload.ContentType(), Size: int64(len(content)), Path: upload.Path(), Content: content}, nil
}

// Open restores the bytes without creating a temporary file.
func (a Attachment) Open() io.Reader { return bytes.NewReader(a.Content) }

// AttachmentsFromRequest enumerates repeated and nested native uploads.
func AttachmentsFromRequest(r *web.Request) ([]Attachment, error) {
	input, err := r.Bind[map[string]any]()
	if err != nil {
		return nil, err
	}
	var attachments []Attachment
	_, err = walkInput(input, func(upload *web.Upload) error {
		attachment, err := AttachmentFromUpload(upload)
		if err != nil {
			return err
		}
		attachments = append(attachments, attachment)
		return nil
	})
	return attachments, err
}

// walkInput removes files from payload data without touching a text field
// called attachments. Sorted keys make upload enumeration deterministic.
func walkInput(value any, upload func(*web.Upload) error) (any, error) {
	switch value := value.(type) {
	case *web.Upload:
		if upload != nil {
			return nil, upload(value)
		}
		return nil, nil
	case map[string]any:
		out := make(map[string]any, len(value))
		for _, key := range slices.Sorted(maps.Keys(value)) {
			clean, err := walkInput(value[key], upload)
			if err != nil {
				return nil, err
			}
			if _, file := value[key].(*web.Upload); !file {
				out[key] = clean
			}
		}
		return out, nil
	case []any:
		out := make([]any, 0, len(value))
		for _, item := range value {
			clean, err := walkInput(item, upload)
			if err != nil {
				return nil, err
			}
			if _, file := item.(*web.Upload); !file {
				out = append(out, clean)
			}
		}
		return out, nil
	default:
		return value, nil
	}
}

type Exception struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Trace   string `json:"trace"`
}

// WebhookCall is a native Laravel model, queryable with model.Query[WebhookCall].
type WebhookCall struct {
	ID          int64                   `json:"id"`
	Name        string                  `json:"name"`
	URL         string                  `json:"url"`
	Headers     db.JSON[http.Header]    `json:"headers"`
	Payload     db.JSON[map[string]any] `json:"payload"`
	Attachments *db.JSON[[]Attachment]  `json:"attachments"`
	Exception   *db.JSON[Exception]     `json:"exception"`
	CreatedAt   time.Time               `json:"created_at"`
	UpdatedAt   time.Time               `json:"updated_at"`
}

func (WebhookCall) TableName() string { return "webhook_calls" }

// GetAttachments also reads legacy PHP payload attachments for imported rows.
// An explicitly empty attachments column takes precedence over legacy data.
func (c WebhookCall) GetAttachments() ([]Attachment, error) {
	if c.Attachments != nil {
		return slices.Clone(c.Attachments.V), nil
	}
	legacy, ok := c.Payload.V["attachments"]
	if !ok {
		return nil, nil
	}
	encoded, err := json.Marshal(legacy)
	if err != nil {
		return nil, err
	}
	var attachments []Attachment
	if err := json.Unmarshal(encoded, &attachments); err != nil {
		return nil, fmt.Errorf("webhookclient: decode legacy attachments: %w", err)
	}
	return attachments, nil
}

type DatabaseWebhookCallModel struct{}

func (DatabaseWebhookCallModel) StoreWebhook(ctx context.Context, r *web.Request, cfg WebhookConfig, attachments []Attachment) (WebhookCall, error) {
	input, err := r.Bind[map[string]any]()
	if err != nil {
		return WebhookCall{}, err
	}
	clean, err := walkInput(input, nil)
	if err != nil {
		return WebhookCall{}, err
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return WebhookCall{}, err
	}
	payload := make(map[string]any, len(query))
	for key, values := range query {
		if len(values) == 1 {
			payload[key] = values[0]
		} else {
			payload[key] = values
		}
	}
	maps.Copy(payload, clean.(map[string]any))
	call := WebhookCall{Name: cfg.Name, URL: r.FullURL(), Headers: db.NewJSON(HeadersToStore(r.Header, cfg.StoreHeaders)), Payload: db.NewJSON(payload)}
	stored := db.NewJSON([]Attachment{})
	if cfg.StoreAttachments {
		stored.V = append(stored.V, attachments...)
	}
	call.Attachments = &stored
	err = model.Create(ctx, &call)
	return call, err
}

func (DatabaseWebhookCallModel) SaveException(ctx context.Context, call *WebhookCall, failure error) error {
	var exception *db.JSON[Exception]
	if failure != nil {
		code := 0
		if coded, ok := failure.(interface{ Code() int }); ok {
			code = coded.Code()
		}
		value := db.NewJSON(Exception{Code: code, Message: failure.Error(), Trace: string(debug.Stack())})
		exception = &value
	}
	return model.Update(ctx, call, db.Values{"exception": exception})
}

// HeadersToStore preserves repeated values and selects names case-insensitively.
// A single * entry selects all headers. The default empty slice selects none.
func HeadersToStore(headers http.Header, names []string) http.Header {
	selected := make(http.Header)
	for name, values := range headers {
		if slices.Contains(names, "*") || slices.ContainsFunc(names, func(want string) bool { return strings.EqualFold(name, want) }) {
			selected[http.CanonicalHeaderKey(name)] = slices.Clone(values)
		}
	}
	return selected
}

// Migration creates the default schema. Custom models own their migrations.
var Migration = db.Migration{Name: "2026_12_02_000001_create_webhook_calls_table", Run: func(ctx context.Context) error {
	return schema.Create(ctx, "webhook_calls", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("url").Length(512)
		table.JSON("headers").Nullable()
		table.JSON("payload").Nullable()
		table.JSON("attachments").Nullable()
		table.JSON("exception").Nullable()
		table.Timestamps()
		table.Index("created_at")
	})
}}

// Prune removes only calls strictly older than the calendar-day cutoff.
// Nil disables deletion. The native clock makes retention testable.
func Prune(ctx context.Context, days *int) (int64, error) {
	if days == nil {
		return 0, nil
	}
	if *days < 0 {
		return 0, fmt.Errorf("webhookclient: delete_after_days must not be negative")
	}
	return model.Query[WebhookCall]().WhereLt("created_at", date.Now(ctx).AddDate(0, 0, -*days)).Delete(ctx)
}
