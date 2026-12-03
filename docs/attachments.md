---
title: Storing attachments
weight: 6
---

By default, the package collects native Laravel uploads, including nested and repeated file fields. Files are stored in the dedicated attachments column, separate from the payload. A text or JSON input field called `attachments` is never overwritten.

Each `Attachment` holds the original filename, detected MIME type, size, upload error code, original temporary path and content. Content uses `[]byte`, which JSON stores as base64. The temporary path is metadata only and is not usable after the request finishes.

```go
files, err := call.GetAttachments()
if err != nil {
    return err
}
for _, file := range files {
    reader := file.Open()
    // Copy reader to your chosen destination.
    _ = reader
}
```

`Open` reads persisted bytes without creating a temporary file. Treat filenames as untrusted metadata, never filesystem paths. `GetAttachments` reads the dedicated column first, including an explicitly empty list. If that column is nil, it can decode PHP-style legacy `payload["attachments"]` metadata. Malformed legacy data returns an error. This is an import convenience, not automatic PHP database schema migration.

Set `cfg.StoreAttachments = false` to skip file-content extraction entirely. New calls store an explicit empty attachments list when no files are retained, including when extraction is disabled. This prevents ordinary payload fields from being interpreted as legacy attachments. Existing imported rows with a nil attachments column keep the legacy fallback.

Set `cfg.Attachments` to your own extraction function to choose specific files or add validation. The default `AttachmentsFromRequest` uses native map binding to enumerate uploads. `AttachmentFromUpload` converts one `*web.Upload` directly.

Laravel consumes multipart bodies before handlers run. The default body-HMAC validator rejects multipart requests with `ErrBodyUnavailable`. Configure a sender-specific validator for its documented multipart authentication, such as a signed metadata header. Do not silently authenticate an empty body.

Keep Laravel's request, field and upload limits enabled. Base64 adds about a third to the stored file size. Apply endpoint-appropriate upload limits and retain only the files you need.
