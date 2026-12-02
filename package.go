package webhookclient

import (
	"context"
	"fmt"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// Endpoint is built with Processor.Endpoint. Bare routes avoid browser CSRF
// and session middleware. Methods default to POST.
type Endpoint struct {
	Path     string
	Methods  []string
	register func(*laravel.Registrar, string) (web.Handler, error)
}

type Config struct {
	Endpoints []Endpoint
	// SigningSecret defaults to WEBHOOK_CLIENT_SECRET. Per-endpoint secrets win.
	SigningSecret string
	// DeleteAfterDays defaults to 30. Nil disables pruning.
	DeleteAfterDays *int
	// WithoutMigration leaves schema management to an application's custom model.
	WithoutMigration bool
}

type Package struct{ configure []func(*Config) }

func New(configure ...func(*Config)) *Package { return &Package{configure: configure} }

func (p *Package) Register(app *laravel.Registrar) error {
	days := app.Env().Int("WEBHOOK_CLIENT_DELETE_AFTER_DAYS", 30)
	cfg := Config{SigningSecret: app.Env().String("WEBHOOK_CLIENT_SECRET", ""), DeleteAfterDays: &days}
	for _, change := range p.configure {
		change(&cfg)
	}
	if cfg.DeleteAfterDays != nil && *cfg.DeleteAfterDays < 0 {
		return fmt.Errorf("webhookclient: delete_after_days must not be negative")
	}
	if !cfg.WithoutMigration {
		app.Migrations(Migration)
	}
	var retention *int
	if cfg.DeleteAfterDays != nil {
		value := *cfg.DeleteAfterDays
		retention = &value
	}
	app.Commands(&pruneCommand{days: retention})
	for _, endpoint := range cfg.Endpoints {
		if endpoint.Path == "" || endpoint.register == nil {
			return fmt.Errorf("webhookclient: build endpoints with Processor.Endpoint")
		}
		methods := append([]string(nil), endpoint.Methods...)
		if len(methods) == 0 {
			methods = []string{"POST"}
		}
		for i, method := range methods {
			methods[i] = strings.ToUpper(method)
			switch methods[i] {
			case "GET", "QUERY", "POST", "PUT", "PATCH", "DELETE":
			default:
				return fmt.Errorf("webhookclient: unsupported method %q", method)
			}
		}
		handler, err := endpoint.register(app, cfg.SigningSecret)
		if err != nil {
			return err
		}
		app.Bare(func(route *routing.Router, _ *config.Config) {
			route.Match(methods, endpoint.Path, handler)
		})
	}
	return nil
}

type pruneCommand struct{ days *int }

func (*pruneCommand) Name() string        { return "webhook-client:prune" }
func (*pruneCommand) Description() string { return "Delete old stored webhook calls" }
func (c *pruneCommand) Run(ctx context.Context, out *console.Console) error {
	count, err := Prune(ctx, c.days)
	if err != nil {
		return err
	}
	out.Successf("Deleted %d webhook calls.", count)
	return nil
}

var _ laravel.Package = (*Package)(nil)
