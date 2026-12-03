---
title: Customizing the package
weight: 5
---

## Creating your own signature validator

Assign a function to `WebhookConfig.SignatureValidator`:

```go
func configureValidator(cfg *webhookclient.WebhookConfig) {
    cfg.SignatureValidator = func(r *web.Request, config webhookclient.WebhookConfig) (bool, error) {
        return webhookclient.DefaultSignatureValidator(r, config)
    }
}
```

Replace the function body with the sender's signature verification. Return false for an invalid signature or an error if verification could not be performed. If you read the original body, restore it for storage and later processing.

## Creating your own webhook profile

A webhook profile determines if a validated request should be stored and processed:

```go
func configureProfile(cfg *webhookclient.WebhookConfig) {
    cfg.WebhookProfile = func(r *web.Request) (bool, error) {
        payload, err := r.JSON[struct {
            Type string `json:"type"`
        }]()
        return payload.Type == "invoice.paid", err
    }
}
```

## Using your own WebhookCall model

To change how webhooks are stored, pass a model implementing this interface to `NewProcessor`:

```go
type WebhookCallModel[T any] interface {
    StoreWebhook(context.Context, *web.Request, webhookclient.WebhookConfig, []webhookclient.Attachment) (T, error)
    SaveException(context.Context, *T, error) error
}
```

`StoreWebhook` should return a saved model. `SaveException` stores an error, or clears it when passed `nil`. Your call type is also passed to the processing job.

Set `cfg.WithoutMigration = true` when supplying your own schema. Register your migrations and use your model's lookup and pruning methods.

## Creating your own webhook response

Assign `WebhookResponse` to change the response for accepted or profile-ignored requests:

```go
func configureResponse(cfg *webhookclient.WebhookConfig) {
    cfg.WebhookResponse = func(r *web.Request, config webhookclient.WebhookConfig) (*web.Response, error) {
        return web.Text("accepted").WithStatus(202), nil
    }
}
```

Errors still use Laravel's error response.

## Replaying stored calls

After investigating and fixing a processing failure, pass the saved call to the same processor:

```go
func replay(ctx context.Context, processor *webhookclient.Processor[webhookclient.WebhookCall], call webhookclient.WebhookCall) error {
    return processor.Dispatch(ctx, &call)
}
```

This clears the previous exception and queues the call again without creating another row or repeating HTTP signature verification.
