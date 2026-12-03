# Receive webhooks in Laravel Go apps

[![Latest version](https://img.shields.io/github/v/release/spatie/laravel-webhook-client-go?style=flat-square)](https://github.com/spatie/laravel-webhook-client-go/releases)
[![Tests](https://img.shields.io/github/actions/workflow/status/spatie/laravel-webhook-client-go/ci.yml?branch=main&style=flat-square)](https://github.com/spatie/laravel-webhook-client-go/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/spatie/laravel-webhook-client-go.svg)](https://pkg.go.dev/github.com/spatie/laravel-webhook-client-go)

A webhook is a way for an app to provide information to another app about a specific event. The way the two apps communicate is with a simple HTTP request.

This package allows you to receive webhooks in a Laravel Go app. It has support for verifying signed calls, storing payloads and processing the payloads in a queued job. Signature validators, profiles, responses, storage models and processing jobs are all replaceable.

## Support us

[<img src="https://spatie.be/github-ad-image/laravel-webhook-client-go.jpg" alt="Support Spatie's open source work" width="419px" />](https://spatie.be/github-ad-click/laravel-webhook-client-go)

We invest a lot of resources into creating [best in class open source packages](https://spatie.be/open-source). You can support us by [buying one of our paid products](https://spatie.be/open-source/support-us).

We highly appreciate you sending us a postcard from your hometown, mentioning which of our package(s) you are using. You'll find our address on [our contact page](https://spatie.be/about-us). We publish all received postcards on [our virtual postcard wall](https://spatie.be/open-source/postcards).

## Installation

Requires Go 1.27 or newer and Laravel Go `go.laravel.com v0.1.0`.

```sh
go get github.com/spatie/laravel-webhook-client-go@v0.1.1
```

### Configuring the package

Create a job that processes the stored call. The native queue can reload the model when the worker runs:

```go
type ProcessWebhook struct {
    Call webhookclient.WebhookCall `json:"call" queue:"model"`
}

func (j ProcessWebhook) Handle(ctx context.Context) error {
    // Process j.Call.Payload.V using your application's business logic.
    return nil
}
```

Configure a processor and install the package in `bootstrap/app.go`. Import `github.com/spatie/laravel-webhook-client-go` as `webhookclient`:

```go
endpoint := webhookclient.NewProcessor(
    webhookclient.NewWebhookConfig("default", ""),
    webhookclient.DatabaseWebhookCallModel{},
    webhookclient.NewQueuedJob(func(call webhookclient.WebhookCall) ProcessWebhook {
        return ProcessWebhook{Call: call}
    }),
)

// In laravel.Options:
Packages: []laravel.Package{
    webhookclient.New(func(cfg *webhookclient.Config) {
        cfg.Endpoints = []webhookclient.Endpoint{endpoint.Endpoint("/webhooks")}
    }),
},
```

Set `WEBHOOK_CLIENT_SECRET` to the sending app's secret. A nonempty endpoint secret takes precedence. Configuration callbacks override environment defaults. The package registers the actual job type with Laravel. Use a persistent queue in production, not the `sync` driver.

### Preparing the database

Register your application's database driver, such as `sqlite.Driver`, `postgres.Driver` or `mysql.Driver`. This package does not select a production driver. Its migration creates `webhook_calls`, including a separate attachments column. Run `laravel migrate`. A database queue also needs Laravel's `queue.CreateTables` migration.

### Taking care of routing

`endpoint.Endpoint("/webhooks")` registers a POST route. Package routes use Laravel's bare route group without browser sessions, CSRF validation or an API prefix. Your global middleware still applies.

## Usage

First, the package verifies the signature. Invalid signatures fire `InvalidWebhookSignatureEvent`, return a `500` by default and never reach storage. A webhook profile then decides whether the request should be stored and processed. Ignored requests receive the configured successful response without queuing work.

Accepted requests are stored before your native Laravel job is dispatched. Dispatch failures are saved in the call's exception field and returned. After dispatch, the package returns `{"message":"ok"}` by default. It does not deduplicate deliveries automatically.

Read the [documentation](https://spatie.be/docs/laravel-webhook-client-go/v1/introduction) or the [repository docs](docs/introduction.md) for signature verification, custom models and jobs, multiple senders, attachments, replay and pruning. New calls keep file attachments separate from ordinary payload fields even when attachment extraction is disabled. The docs follow the PHP README's installation and usage sections, with Go examples and explicit behavior differences.

## Testing

```sh
go test -race ./...
```

## Changelog

Please see [CHANGELOG](CHANGELOG.md) for more information on what has changed recently.

## Contributing

Please see [CONTRIBUTING](CONTRIBUTING.md) for details. Coding agents should read [AGENTS.md](AGENTS.md) and load the relevant skills in `.agents/skills/`.

## Security Vulnerabilities

Please review [our security policy](SECURITY.md) on how to report security vulnerabilities.

## Credits

- [Freek Van der Herten](https://github.com/freekmurze)
- [All Contributors](https://github.com/spatie/laravel-webhook-client-go/graphs/contributors)

## License

The MIT License (MIT). Please see [License File](LICENSE.md) for more information.
