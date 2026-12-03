---
title: Storing attachments
weight: 6
---

The package stores uploaded files separately from the webhook payload. You can read them from a stored call:

```go
func attachments(call webhookclient.WebhookCall) ([]webhookclient.Attachment, error) {
    return call.GetAttachments()
}
```

Each attachment includes its original filename, MIME type, size and content. Call `attachment.Open()` to read the saved bytes. The original temporary path is not usable after the request finishes.

Set `WebhookConfig.StoreAttachments = false` to skip storing file contents. A regular input field called `attachments` remains part of the payload and is not treated as an uploaded file. Imported rows without a separate attachments value can still read PHP-style attachment metadata from the payload.

Laravel Go consumes multipart bodies before the handler runs. For multipart webhooks, use the sender's documented authentication scheme in a custom signature validator. The default body-HMAC validator cannot verify those requests. Keep request and upload limits enabled.
