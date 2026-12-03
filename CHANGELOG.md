# Changelog

All notable changes will be documented here.

## 0.1.1 - 2026-12-03

- Keep ordinary payload fields separate from attachments even when no files are retained.
- Store an explicit empty attachments list on new calls, preserving legacy fallback only for older rows.

## 0.1.0 - 2026-12-03

- Port Webhook Client to the official Laravel Go beta.
- Receive signed requests with replaceable validators, profiles and responses.
- Persist calls and attachments through the default or a custom typed model.
- Register and dispatch custom native queue jobs, with stored dispatch failures and replay.
- Support multiple endpoints, selected headers, configurable HTTP methods and clock-aware pruning.
- Include PHP-structured docs and native HTTP, SQLite and queue-worker tests.
