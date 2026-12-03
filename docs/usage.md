---
title: Usage
weight: 3
---

With the installation out of the way, let's take a look at how this package handles webhooks. First, it verifies if the signature of the request is valid. If it is not, it returns `ErrInvalidSignature` and fires `InvalidWebhookSignatureEvent`. Requests with invalid signatures will not be stored in the database.

Next, the request is passed to a webhook profile. A webhook profile determines if a request should be stored and processed by your app. It allows you to filter out webhook requests that aren't of interest to your app.

If the profile determines that the request should be processed, the package first stores it in `webhook_calls`. After that, it passes the saved `WebhookCall` model to your queued job. Offloading the real processing work allows for speedy responses. Should an error occur while queueing the job, the package stores it in the call's `exception` field and returns the error.

After the job has been dispatched, a webhook response determines the HTTP response. By default, an `{"message":"ok"}` response with a `200` status is returned. Profile-ignored requests receive the same response.

## Verifying the signature of incoming webhooks

This package assumes that an incoming webhook request has a header that can be used to verify the payload has not been tampered with. Set `SignatureHeaderName` on the webhook config to change its name. The default is `Signature`.

The default validator computes a lowercase hexadecimal HMAC-SHA256 signature over the original request body:

```go
func signature(body []byte, secret string) string {
    mac := hmac.New(sha256.New, []byte(secret))
    mac.Write(body)
    return hex.EncodeToString(mac.Sum(nil))
}
```

If the computed signature matches the header, the request is passed to the webhook profile. Otherwise, the package responds with a `500` and discards the request.

## Creating your own signature validator

A signature validator is a function assigned to `WebhookConfig.SignatureValidator`. See [creating your own signature validator](customizing-the-package.md#creating-your-own-signature-validator) for an example.

## Determining which webhook requests should be stored and processed

After the signature is validated, the request is passed to a webhook profile. If the sending app sends events your app isn't interested in, you can use this profile to filter them out.

By default, all requests with a valid signature are stored and processed.

## Creating your own webhook profile

Assign a function to `WebhookConfig.WebhookProfile`. It returns whether the request should be stored and processed. See [creating your own webhook profile](customizing-the-package.md#creating-your-own-webhook-profile) for an example.

## Storing and processing webhooks

After the signature is validated and the profile has accepted the request, the package stores it using `DatabaseWebhookCallModel`. The call's `Payload.V` field contains the request input. Body fields take precedence over query values. Unlike PHP, Go leaves bracketed query names as literal keys.

Headers are not stored by default. Set `StoreHeaders` to a slice of header names, or `[]string{"*"}` to store all headers.

To customize the table name or storage behavior, pass your own model to `NewProcessor`. See [using your own WebhookCall model](customizing-the-package.md#using-your-own-webhookcall-model).

Next, the saved call is passed to the job you configured during installation. A job is any serializable struct with a `Handle(context.Context) error` method:

```go
type ProcessWebhook struct {
    Call webhookclient.WebhookCall `json:"call" queue:"model"`
}

func (j ProcessWebhook) Handle(ctx context.Context) error {
    // Process j.Call.Payload.V here.
    return nil
}
```

With a persistent queue, later processing failures are handled by Laravel's failed-job system. The request's exception field records dispatch failures, not errors from a later worker.

## Creating your own webhook response

Assign a function to `WebhookConfig.WebhookResponse` to change the successful response. See [creating your own webhook response](customizing-the-package.md#creating-your-own-webhook-response).

## Handling incoming webhook request for multiple apps

Create a processor for each sender with its own name and secret, then add their endpoints to the package:

```go
func Webhooks() laravel.Package {
    job := webhookclient.NewQueuedJob(func(call webhookclient.WebhookCall) ProcessWebhook {
        return ProcessWebhook{Call: call}
    })
    first := webhookclient.NewProcessor(
        webhookclient.NewWebhookConfig("webhook-sending-app-1", "secret-for-app-1"),
        webhookclient.DatabaseWebhookCallModel{}, job,
    )
    second := webhookclient.NewProcessor(
        webhookclient.NewWebhookConfig("webhook-sending-app-2", "secret-for-app-2"),
        webhookclient.DatabaseWebhookCallModel{}, job,
    )
    return webhookclient.New(func(cfg *webhookclient.Config) {
        cfg.Endpoints = []webhookclient.Endpoint{
            first.Endpoint("/receiving-url-for-app-1"),
            second.Endpoint("/receiving-url-for-app-2"),
        }
    })
}
```

## Change route method

POST is the default. Pass a method to `Endpoint` to use GET, QUERY, PUT, PATCH or DELETE instead. Pass several methods to register them on the same endpoint:

```go
func webhookEndpoint(processor *webhookclient.Processor[webhookclient.WebhookCall]) webhookclient.Endpoint {
    return processor.Endpoint("/receiving-url", "post", "put")
}
```

## Using the package without a controller

If you don't want to use the provided routes, you can use `Processor.Process` in your own handler. It verifies the signature, calls the profile, stores the request and queues the processing job:

```go
func handleWebhook(r *web.Request, processor *webhookclient.Processor[webhookclient.WebhookCall]) (*web.Response, error) {
    return processor.Process(r)
}
```

When you don't install a package endpoint, register your job with `laravel.Options.Jobs` and add `webhookclient.Migration` to your migrations. Direct processors use their explicit configuration rather than the package's environment defaults.

## Deleting models

Whenever a webhook comes in, the package stores a `WebhookCall` model. After a while, you might want to delete old models.

By default, calls older than 30 days are deleted when you run:

```sh
laravel webhook-client:prune
```

Set `WEBHOOK_CLIENT_DELETE_AFTER_DAYS` to change the retention period. You can also set `cfg.DeleteAfterDays` in the package callback, or set it to `nil` to disable deletion. Schedule the command at an interval you choose. A custom storage model needs its own pruning policy.
