// Package webhookclient receives signed webhooks in Laravel Go applications.
package webhookclient

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/event"
	"go.laravel.com/queue"
	"go.laravel.com/web"
)

var (
	ErrInvalidSignature    = errors.New("webhookclient: invalid webhook signature")
	ErrSigningSecretNotSet = errors.New("webhookclient: signing secret not set")
	ErrBodyUnavailable     = errors.New("webhookclient: original multipart body unavailable, use a sender-specific validator")
)

// WebhookConfig holds the policies for one webhook sender. Policies must be safe
// for concurrent requests. Use NewWebhookConfig to start with the defaults.
type WebhookConfig struct {
	Name                string
	SigningSecret       string
	SignatureHeaderName string
	SignatureValidator  func(*web.Request, WebhookConfig) (bool, error)
	WebhookProfile      func(*web.Request) (bool, error)
	WebhookResponse     func(*web.Request, WebhookConfig) (*web.Response, error)
	StoreHeaders        []string
	StoreAttachments    bool
	// Attachments extracts uploads after authentication and filtering.
	Attachments func(*web.Request) ([]Attachment, error)
}

func NewWebhookConfig(name, secret string) WebhookConfig {
	return WebhookConfig{
		Name: name, SigningSecret: secret, SignatureHeaderName: "Signature",
		SignatureValidator: DefaultSignatureValidator,
		WebhookProfile:     func(*web.Request) (bool, error) { return true, nil },
		WebhookResponse: func(*web.Request, WebhookConfig) (*web.Response, error) {
			return web.JSON(map[string]string{"message": "ok"}), nil
		},
		StoreAttachments: true,
		Attachments:      AttachmentsFromRequest,
	}
}

// DefaultSignatureValidator compares lowercase hexadecimal HMAC-SHA256 over
// the exact body bytes, not a re-encoded JSON payload.
func DefaultSignatureValidator(r *web.Request, cfg WebhookConfig) (bool, error) {
	signature := r.Header.Get(cfg.SignatureHeaderName)
	if signature == "" {
		return false, nil
	}
	if cfg.SigningSecret == "" {
		return false, ErrSigningSecretNotSet
	}
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/") {
		return false, ErrBodyUnavailable
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return false, err
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	mac := hmac.New(sha256.New, []byte(cfg.SigningSecret))
	_, _ = mac.Write(body)
	return hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(signature)), nil
}

// InvalidWebhookSignatureEvent is emitted before an invalid call is discarded.
// Keep this event in-process because it contains the live request and policies.
type InvalidWebhookSignatureEvent struct {
	Request *web.Request
	Config  WebhookConfig
}

// WebhookCallModel replaces storage and exception handling together. T can be
// your own model type, with its own table and fields.
type WebhookCallModel[T any] interface {
	StoreWebhook(context.Context, *web.Request, WebhookConfig, []Attachment) (T, error)
	SaveException(context.Context, *T, error) error
}

// NativeJob is a serializable Laravel job. Live dependencies belong in services.
type NativeJob interface{ Handle(context.Context) error }

// QueuedJob binds a typed call to its actual native job type. Laravel registers
// that type for worker decoding as well as using it for dispatch.
type QueuedJob[T any] struct {
	factory    func(T) any
	sample     any
	Connection string
	Queue      string
}

func NewQueuedJob[T any, J NativeJob](factory func(T) J) QueuedJob[T] {
	if factory == nil {
		return QueuedJob[T]{}
	}
	var sample J
	return QueuedJob[T]{factory: func(call T) any { return factory(call) }, sample: sample}
}

// Register makes the selected concrete type available to native queue workers.
// It also supports packages that dispatch these jobs outside a Processor.
func (j QueuedJob[T]) Register(app *laravel.Registrar) {
	app.Jobs(j.sample)
}

func (j QueuedJob[T]) Dispatch(ctx context.Context, call T) error {
	if j.factory == nil {
		return errors.New("webhookclient: processing job is required")
	}
	pending := &queue.PendingDispatch{}
	if j.Connection != "" {
		pending = pending.OnConnection(j.Connection)
	}
	if j.Queue != "" {
		pending = pending.OnQueue(j.Queue)
	}
	_, err := pending.Dispatch(ctx, j.factory(call))
	return err
}

// Processor authenticates, filters, stores, dispatches and responds. Configure
// it before use and treat its settings as immutable while requests are running.
type Processor[T any] struct {
	Config WebhookConfig
	Model  WebhookCallModel[T]
	Job    QueuedJob[T]
}

func NewProcessor[T any](cfg WebhookConfig, model WebhookCallModel[T], job QueuedJob[T]) *Processor[T] {
	return &Processor[T]{Config: cfg, Model: model, Job: job}
}

func (p *Processor[T]) validate() error {
	if p.Config.Name == "" || p.Config.SignatureValidator == nil || p.Config.WebhookProfile == nil || p.Config.WebhookResponse == nil || p.Model == nil || p.Job.factory == nil {
		return errors.New("webhookclient: name, validator, profile, response, model and processing job are required")
	}
	return nil
}

// Process can also be called directly from an application's own controller.
func (p *Processor[T]) Process(r *web.Request) (*web.Response, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	if err := r.Err(); err != nil {
		return nil, err
	}
	valid, err := p.Config.SignatureValidator(r, p.Config)
	if err != nil {
		return nil, err
	}
	if !valid {
		err := event.Dispatch(r, InvalidWebhookSignatureEvent{Request: r, Config: p.Config})
		return nil, errors.Join(ErrInvalidSignature, err)
	}
	process, err := p.Config.WebhookProfile(r)
	if err != nil {
		return nil, err
	}
	if process {
		var attachments []Attachment
		if p.Config.StoreAttachments && p.Config.Attachments != nil {
			attachments, err = p.Config.Attachments(r)
			if err != nil {
				return nil, err
			}
		}
		call, err := p.Model.StoreWebhook(r, r, p.Config, attachments)
		if err != nil {
			return nil, err
		}
		if err := p.Dispatch(r, &call); err != nil {
			return nil, err
		}
	}
	return p.Config.WebhookResponse(r, p.Config)
}

// Dispatch retries a stored call, clearing the previous exception first.
// A failed enqueue is persisted and returned to the caller.
func (p *Processor[T]) Dispatch(ctx context.Context, call *T) error {
	if err := p.Model.SaveException(ctx, call, nil); err != nil {
		return err
	}
	if err := p.Job.Dispatch(ctx, *call); err != nil {
		return errors.Join(err, p.Model.SaveException(ctx, call, err))
	}
	return nil
}

func (p *Processor[T]) register(app *laravel.Registrar, secret string) (web.Handler, error) {
	copy := *p
	if copy.Config.SigningSecret == "" {
		copy.Config.SigningSecret = secret
	}
	copy.Config.StoreHeaders = append([]string(nil), p.Config.StoreHeaders...)
	if err := copy.validate(); err != nil {
		return nil, fmt.Errorf("webhook %q: %w", copy.Config.Name, err)
	}
	copy.Job.Register(app)
	return func(r *web.Request) *web.Response {
		response, err := copy.Process(r)
		if err != nil {
			return web.Fail(err)
		}
		return response
	}, nil
}

// Endpoint registers one route. Several routes may share one processor.
func (p *Processor[T]) Endpoint(path string, methods ...string) Endpoint {
	return Endpoint{Path: path, Methods: append([]string(nil), methods...), register: p.register}
}
