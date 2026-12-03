# Receive webhooks in Laravel Go apps

[![Latest version](https://img.shields.io/github/v/release/spatie/laravel-webhook-client-go?style=flat-square)](https://github.com/spatie/laravel-webhook-client-go/releases)
[![Tests](https://img.shields.io/github/actions/workflow/status/spatie/laravel-webhook-client-go/ci.yml?branch=main&style=flat-square)](https://github.com/spatie/laravel-webhook-client-go/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/spatie/laravel-webhook-client-go.svg)](https://pkg.go.dev/github.com/spatie/laravel-webhook-client-go)

A webhook is a way for an app to provide information to another app about a specific event. The way the two apps communicate is with a simple HTTP request.

This package allows you to receive webhooks in a Laravel Go app. It has support for verifying signed calls, storing payloads and processing the payloads in a queued job.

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

Configure a processor and add the returned package to `laravel.Options.Packages` in `bootstrap/app.go`. Import `github.com/spatie/laravel-webhook-client-go` as `webhookclient`:

```go
func Webhooks() laravel.Package {
    processor := webhookclient.NewProcessor(
        webhookclient.NewWebhookConfig("default", ""),
        webhookclient.DatabaseWebhookCallModel{},
        webhookclient.NewQueuedJob(func(call webhookclient.WebhookCall) ProcessWebhook {
            return ProcessWebhook{Call: call}
        }),
    )
    return webhookclient.New(func(cfg *webhookclient.Config) {
        cfg.Endpoints = []webhookclient.Endpoint{processor.Endpoint("/webhooks")}
    })
}
```

Set `WEBHOOK_CLIENT_SECRET` to a valid webhook secret provided by the sending app. This package tries to store and respond to the webhook as fast as possible. Processing is done via a queued job. It's recommended to use a real queue driver instead of the `sync` driver.

### Preparing the database

By default, webhook calls are saved in the database. Register your application's database driver and run `laravel migrate` to create `webhook_calls`. A database queue also needs Laravel's `queue.CreateTables` migration.

### Taking care of routing

At the app that sends webhooks, configure the receiving URL. `processor.Endpoint("/webhooks")` registers a POST route without browser sessions, CSRF validation or an API prefix. Your global middleware still applies.

## Usage

With the installation out of the way, let's take a look at how this package handles webhooks. First, it verifies if the signature is valid. If it is not, it returns an error and fires `InvalidWebhookSignatureEvent`. Requests with invalid signatures are not stored in the database.

Next, the request is passed to a webhook profile that determines if it should be stored and processed. If accepted, it is stored in `webhook_calls` and passed to your queued job. Dispatch errors are stored in the call's `exception` field and returned.

After dispatch, the package returns `{"message":"ok"}` with a `200` status by default. You can create your own response.

Read the [usage guide](docs/usage.md) for signature verification, profiles, storage, multiple senders and deleting old calls. See [customizing the package](docs/customizing-the-package.md) for custom validators, models and responses, or browse the [full documentation](https://spatie.be/docs/laravel-webhook-client-go/v1/introduction).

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
