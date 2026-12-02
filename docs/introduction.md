---
title: Introduction
weight: 1
---

A webhook is a way for an app to provide information to another app about a specific event. The way the two apps communicate is with a simple HTTP request.

This package allows you to receive webhooks in a Laravel Go app. It has support for verifying signed calls, storing payloads and processing the payloads in a queued job.

Your application controls the signature validator, webhook profile, webhook response, storage model and processing job. A custom model stays typed through persistence, queue dispatch, worker execution and replay. You can receive calls from several apps with different secrets and policies.

Start with [installation and setup](installation-and-setup.md), then read [usage](usage.md). The sections follow the PHP package's README, its current documentation source. See [customizing the package](customizing-the-package.md) for the extension contracts and [storing attachments](attachments.md) for file handling.

This is a Go port of [spatie/laravel-webhook-client](https://github.com/spatie/laravel-webhook-client), using [the Rust port](https://github.com/spatie/laravel-webhook-client-rust) as an implementation reference. It requires the official Laravel Go beta, not Goravel.
