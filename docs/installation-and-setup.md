---
title: Installation and setup
weight: 2
---

## Upgrading to v0.1.4

Upgrade Laravel Go to v0.7.0 with this package. Apply the [v0.6 and v0.7 migration steps](https://github.com/laravel/go-framework/blob/v0.7.0/docs/upgrade.md) in order. Check inferred table and resource parameter names, custom commands and jobs, and decimal comparisons before deploying.

Requires Go 1.27 or newer and `go.laravel.com v0.7.0`. You can install the package with:

```sh
go get github.com/spatie/laravel-webhook-client-go@v0.1.4
```

## Configuring the package

Create a configuration and a job that will process incoming webhooks:

```go
import (
    "context"

    webhookclient "github.com/spatie/laravel-webhook-client-go"
    laravel "go.laravel.com"
)

type ProcessWebhook struct {
    Call webhookclient.WebhookCall `json:"call" queue:"model"`
}

func (j ProcessWebhook) Handle(ctx context.Context) error {
    // Process j.Call.Payload.V here.
    return nil
}

func Webhooks() laravel.Package {
    processor := webhookclient.NewProcessor(
        webhookclient.NewWebhookConfig("default", ""),
        webhookclient.DatabaseWebhookCallModel{},
        webhookclient.NewQueuedJob(func(call webhookclient.WebhookCall) ProcessWebhook {
            return ProcessWebhook{Call: call}
        }),
    )

    return webhookclient.New(func(cfg *webhookclient.Config) {
        cfg.Endpoints = []webhookclient.Endpoint{
            processor.Endpoint("/webhook-receiving-url"),
        }
    })
}
```

Add `Webhooks()` to `laravel.Options.Packages` in `bootstrap/app.go`. The package registers your job for queue workers.

Set `WEBHOOK_CLIENT_SECRET` to a valid webhook secret. This value should be provided by the app that will send you webhooks. You can also pass a secret to `NewWebhookConfig` for each sender. Callbacks passed to `New` override environment defaults.

This package will try to store and respond to the webhook as fast as possible. Processing the payload is done via a queued job. It's recommended to use a real queue driver instead of the `sync` driver. Use `processor.Job.Connection` and `processor.Job.Queue` to select its connection and queue.

## Preparing the database

By default, webhook calls are saved in the database. The package registers the migration that creates the `webhook_calls` table. Register your application's database driver in `laravel.Options.Drivers`.

Run the migrations:

```sh
laravel migrate
```

A database-backed queue also needs Laravel's `queue.CreateTables` migration.

## Taking care of routing

Finally, let's take care of routing. At the app that sends webhooks, configure the URL where you want webhook requests to be sent. `processor.Endpoint("/webhook-receiving-url")` registers a POST route for that URL. The package uses Laravel's bare route group without browser sessions, an API prefix or CSRF validation. Your global middleware still applies.
