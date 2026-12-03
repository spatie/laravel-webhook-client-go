package webhookclient_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	wc "github.com/spatie/laravel-webhook-client-go"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/web"
)

type ProcessCall struct {
	Call wc.WebhookCall `json:"call" queue:"model"`
}

func (j ProcessCall) Handle(ctx context.Context) error {
	return model.Update(ctx, &j.Call, db.Values{"name": "processed-" + j.Call.Name})
}

func processor(cfg wc.WebhookConfig) *wc.Processor[wc.WebhookCall] {
	return wc.NewProcessor(cfg, wc.DatabaseWebhookCallModel{}, wc.NewQueuedJob(func(call wc.WebhookCall) ProcessCall { return ProcessCall{Call: call} }))
}

func app(t testing.TB, pkg laravel.Package, options ...laraveltest.Option) *laraveltest.Client {
	t.Helper()
	defaults := []laraveltest.Option{laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}), laraveltest.RefreshDatabase}
	return laraveltest.New(t, laravel.Options{Packages: []laravel.Package{pkg}, Drivers: []db.Driver{sqlite.Driver}, Migrations: []db.Migration{{Name: "0001_create_queue_tables", Run: queue.CreateTables}}}, append(defaults, options...)...)
}

func packageFor(p *wc.Processor[wc.WebhookCall]) *wc.Package {
	return wc.New(func(cfg *wc.Config) { cfg.Endpoints = []wc.Endpoint{p.Endpoint("/webhook")} })
}

func sign(body, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func call(t testing.TB, client *laraveltest.Client) wc.WebhookCall {
	t.Helper()
	stored, err := model.Query[wc.WebhookCall]().First(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

func TestSignedRequestsPersistThenRunTheRegisteredJobOnARealWorker(t *testing.T) {
	cfg := wc.NewWebhookConfig("payments", "secret")
	cfg.StoreHeaders = []string{"sIgNaTuRe", "x-trace"}
	p := processor(cfg)
	p.Job.Queue = "payments"
	client := app(t, packageFor(p), laraveltest.Queue("database"))
	body := "{\n  \"id\": \"evt_123\", \"amount\": 731, \"attachments\": [\"ordinary input\"]\n}"
	request := httptest.NewRequest("POST", "http://localhost/webhook?source=sender", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Signature", sign(body, "secret"))
	request.Header["X-Trace"] = []string{"one", "two"}
	request.Header.Set("Authorization", "do not store")
	client.Do(request).AssertOK().AssertSee("ok")
	stored := call(t, client)
	if stored.Name != "payments" || stored.Payload.V["id"] != "evt_123" || stored.Payload.V["source"] != "sender" || !strings.Contains(stored.URL, "source=sender") {
		t.Fatalf("incorrect stored call: %+v", stored)
	}
	if !reflect.DeepEqual(stored.Headers.V.Values("X-Trace"), []string{"one", "two"}) || stored.Headers.V.Get("Authorization") != "" {
		t.Fatalf("incorrect selected headers: %v", stored.Headers.V)
	}
	if !reflect.DeepEqual(stored.Payload.V["attachments"], []any{"ordinary input"}) {
		t.Fatalf("payload attachments overwritten: %v", stored.Payload.V)
	}
	if files, err := stored.GetAttachments(); err != nil || len(files) != 0 {
		t.Fatalf("ordinary payload became attachments: %+v, %v", files, err)
	}
	client.AssertDatabaseCount("jobs", 1)
	// Read fresh model data at execution rather than a stale queued snapshot.
	if err := model.Update(client.Context(), &stored, db.Values{"name": "fresh"}); err != nil {
		t.Fatal(err)
	}
	client.Command("queue:work --queue=payments --stop-when-empty").AssertSuccessful()
	client.AssertDatabaseCount("jobs", 0)
	client.AssertDatabaseHas("webhook_calls", db.Values{"id": stored.ID, "name": "processed-fresh"})
}

func TestInvalidSignatureAndIgnoredProfileNeverStoreOrQueue(t *testing.T) {
	for _, test := range []struct {
		name, signature string
		ignore          bool
		status          int
		event           bool
	}{
		{"missing", "", false, 500, true},
		{"tampered", sign(`{"a":2}`, "secret"), false, 500, true},
		{"uppercase", strings.ToUpper(sign(`{"a":1}`, "secret")), false, 500, true},
		{"profile", sign(`{"a":1}`, "secret"), true, 202, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := wc.NewWebhookConfig("test", "secret")
			cfg.WebhookProfile = func(*web.Request) (bool, error) { return !test.ignore, nil }
			cfg.WebhookResponse = func(*web.Request, wc.WebhookConfig) (*web.Response, error) {
				return web.Text("accepted").WithStatus(202), nil
			}
			client := app(t, packageFor(processor(cfg)))
			queued := queuetest.New(client)
			events := eventtest.New(client, eventtest.Only(wc.InvalidWebhookSignatureEvent{}))
			client.WithHeader("Signature", test.signature).PostBody("/webhook", "application/json", []byte(`{"a":1}`)).AssertStatus(test.status)
			client.AssertDatabaseCount("webhook_calls", 0)
			queued.AssertNothingPushed()
			if test.event {
				events.AssertDispatched[wc.InvalidWebhookSignatureEvent]()
			} else {
				events.AssertNothingDispatched()
			}
		})
	}
}

type FailingJob struct {
	Call wc.WebhookCall `json:"call"`
}

func (FailingJob) Handle(context.Context) error { return errors.New("processing unavailable") }

func TestDispatchFailureIsSavedAndReplayClearsTheException(t *testing.T) {
	p := wc.NewProcessor(wc.NewWebhookConfig("test", "secret"), wc.DatabaseWebhookCallModel{}, wc.NewQueuedJob(func(call wc.WebhookCall) FailingJob { return FailingJob{Call: call} }))
	client := app(t, wc.New(func(cfg *wc.Config) { cfg.Endpoints = []wc.Endpoint{p.Endpoint("/webhook")} }))
	client.WithHeader("Signature", sign(`{"a":1}`, "secret")).PostBody("/webhook", "application/json", []byte(`{"a":1}`)).AssertStatus(500)
	stored := call(t, client)
	if stored.Exception == nil || stored.Exception.V.Message != "processing unavailable" || stored.Exception.V.Trace == "" {
		t.Fatalf("exception not saved: %+v", stored.Exception)
	}
	queued := queuetest.New(client)
	if err := p.Dispatch(client.Context(), &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Exception != nil || call(t, client).Exception != nil {
		t.Fatal("replay did not clear exception")
	}
	queued.AssertPushedTimes[FailingJob](1)
}

type CustomCall struct {
	ID        int64   `json:"id"`
	Sender    string  `json:"sender"`
	EventID   string  `json:"event_id"`
	Exception *string `json:"exception"`
	Processed bool    `json:"processed"`
}

func (CustomCall) TableName() string { return "custom_calls" }

type CustomModel struct{}

func (CustomModel) StoreWebhook(ctx context.Context, r *web.Request, cfg wc.WebhookConfig, _ []wc.Attachment) (CustomCall, error) {
	payload, err := r.JSON[struct {
		ID string `json:"id"`
	}]()
	if err != nil {
		return CustomCall{}, err
	}
	call := CustomCall{Sender: cfg.Name, EventID: payload.ID}
	err = model.Create(ctx, &call)
	return call, err
}
func (CustomModel) SaveException(ctx context.Context, call *CustomCall, failure error) error {
	var message *string
	if failure != nil {
		text := failure.Error()
		message = &text
	}
	return model.Update(ctx, call, db.Values{"exception": message})
}

type CustomJob struct {
	Call CustomCall `json:"call" queue:"model"`
}

func (j CustomJob) Handle(ctx context.Context) error {
	return model.Update(ctx, &j.Call, db.Values{"processed": true})
}

func TestCustomModelAndJobSurviveQueueSerializationAndReplay(t *testing.T) {
	cfg := wc.NewWebhookConfig("stripe", "")
	cfg.SignatureValidator = func(r *web.Request, _ wc.WebhookConfig) (bool, error) {
		return r.Header.Get("Authorization") == "sender token", nil
	}
	cfg.WebhookProfile = func(r *web.Request) (bool, error) {
		body, err := r.JSON[map[string]any]()
		return body["type"] == "invoice.paid", err
	}
	cfg.WebhookResponse = func(*web.Request, wc.WebhookConfig) (*web.Response, error) {
		return web.Text("custom accepted").WithStatus(202), nil
	}
	p := wc.NewProcessor(cfg, CustomModel{}, wc.NewQueuedJob(func(call CustomCall) CustomJob { return CustomJob{Call: call} }))
	pkg := wc.New(func(cfg *wc.Config) {
		cfg.WithoutMigration = true
		cfg.Endpoints = []wc.Endpoint{p.Endpoint("/stripe", "post", "put"), p.Endpoint("/stripe-alias")}
	})
	options := laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		options.Migrations = append(options.Migrations, db.Migration{Name: "0002_custom_calls", Run: func(ctx context.Context) error {
			return db.From(ctx).Schema().Create(ctx, "custom_calls", func(table *db.Blueprint) {
				table.ID()
				table.String("sender")
				table.String("event_id")
				table.Text("exception").Nullable()
				table.Boolean("processed")
			})
		}})
	})
	client := app(t, pkg, options, laraveltest.Queue("database"))
	client.WithHeader("Authorization", "sender token").PostJSON("/stripe", map[string]any{"id": "evt_custom", "type": "invoice.paid"}).AssertStatus(202).AssertSee("custom accepted")
	stored, err := model.Query[CustomCall]().WhereEq("sender", "stripe").WhereEq("event_id", "evt_custom").First(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	client.Command("queue:work --stop-when-empty").AssertSuccessful()
	client.AssertDatabaseHas("custom_calls", db.Values{"id": stored.ID, "processed": true})
	if err := p.Dispatch(client.Context(), &stored); err != nil {
		t.Fatal(err)
	}
	client.Command("queue:work --stop-when-empty").AssertSuccessful()
	client.AssertDatabaseCount("custom_calls", 1)
	client.AssertDatabaseCount("jobs", 0)
}

func TestMultipartUploadsStaySeparateFromPayloadAndCanBeDisabled(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			cfg := wc.NewWebhookConfig("files", "")
			cfg.StoreAttachments = enabled
			cfg.SignatureValidator = func(*web.Request, wc.WebhookConfig) (bool, error) { return true, nil }
			client := app(t, packageFor(processor(cfg)))
			queuetest.New(client)
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			writer.WriteField("attachments", "user input")
			writer.WriteField("nested[key]", "value")
			for i, field := range []string{"documents[0]", "documents[1]", "single"} {
				part, err := writer.CreateFormFile(field, fmt.Sprintf("file%d.txt", i))
				if err != nil {
					t.Fatal(err)
				}
				fmt.Fprintf(part, "content %d", i)
			}
			writer.Close()
			client.PostBody("/webhook", writer.FormDataContentType(), body.Bytes()).AssertOK()
			stored := call(t, client)
			if stored.Payload.V["attachments"] != "user input" {
				t.Fatalf("overwritten ordinary input: %+v", stored.Payload.V)
			}
			if enabled {
				files, err := stored.GetAttachments()
				if err != nil || len(files) != 3 {
					t.Fatalf("attachments = %+v, %v", files, err)
				}
				for i, file := range files {
					content, _ := io.ReadAll(file.Open())
					if string(content) != fmt.Sprintf("content %d", i) || file.Size != 9 || file.OriginalName != fmt.Sprintf("file%d.txt", i) {
						t.Fatalf("incorrect file: %+v", file)
					}
				}
			} else {
				files, err := stored.GetAttachments()
				if err != nil || len(files) != 0 {
					t.Fatalf("disabled attachments = %+v, %v", files, err)
				}
			}
		})
	}
}

func TestRetentionUsesFrozenClockAndStrictBoundary(t *testing.T) {
	client := app(t, wc.New())
	now := time.Date(2026, 12, 3, 12, 34, 56, 123456000, time.UTC)
	client.TravelTo(now)
	cutoff := now.AddDate(0, 0, -30)
	for i, created := range []time.Time{cutoff.Add(-time.Microsecond), cutoff, cutoff.Add(time.Microsecond)} {
		stored := wc.WebhookCall{Name: fmt.Sprint(i), URL: "/test", Headers: db.NewJSON(http.Header{}), Payload: db.NewJSON(map[string]any{}), CreatedAt: created, UpdatedAt: created}
		if err := model.Create(client.Context(), &stored); err != nil {
			t.Fatal(err)
		}
	}
	if removed, err := wc.Prune(client.Context(), nil); err != nil || removed != 0 {
		t.Fatalf("disabled prune = %d, %v", removed, err)
	}
	client.Command("webhook-client:prune").AssertSuccessful()
	client.AssertDatabaseCount("webhook_calls", 2)
	client.AssertDatabaseMissing("webhook_calls", db.Values{"name": "0"})
	client.AssertDatabaseHas("webhook_calls", db.Values{"name": "1"})
}

func TestDefaultValidatorPreservesBytesAndRejectsMissingSecretAndMultipart(t *testing.T) {
	body := "{ \"b\": 17, \"a\": 4 }\n"
	cfg := wc.NewWebhookConfig("test", "secret")
	r := web.NewRequest(httptest.NewRequest("POST", "/", strings.NewReader(body)))
	r.Header.Set("Signature", sign(body, "secret"))
	valid, err := wc.DefaultSignatureValidator(r, cfg)
	if err != nil || !valid {
		t.Fatalf("valid = %v, %v", valid, err)
	}
	remaining, _ := io.ReadAll(r.Body)
	if string(remaining) != body {
		t.Fatal("validator consumed signed bytes")
	}
	cfg.SigningSecret = ""
	if _, err := wc.DefaultSignatureValidator(r, cfg); !errors.Is(err, wc.ErrSigningSecretNotSet) {
		t.Fatalf("missing secret error = %v", err)
	}
	cfg.SigningSecret = "secret"
	r.Header.Set("Content-Type", "multipart/form-data; boundary=test")
	if _, err := wc.DefaultSignatureValidator(r, cfg); !errors.Is(err, wc.ErrBodyUnavailable) {
		t.Fatalf("multipart error = %v", err)
	}
}

func TestPackageIsReusableAndPerEndpointSecretsWin(t *testing.T) {
	p := processor(wc.NewWebhookConfig("default", ""))
	other := processor(wc.NewWebhookConfig("other", "explicit"))
	pkg := wc.New(func(cfg *wc.Config) {
		cfg.Endpoints = []wc.Endpoint{p.Endpoint("/default"), other.Endpoint("/other", "put")}
	})
	for _, secret := range []string{"first-app", "second-app"} {
		client := app(t, pkg, laraveltest.Env(map[string]string{"WEBHOOK_CLIENT_SECRET": secret}))
		queued := queuetest.New(client)
		client.WithHeader("Signature", sign(`{"a":1}`, secret)).PostBody("/default", "application/json", []byte(`{"a":1}`)).AssertOK()
		request := httptest.NewRequest("PUT", "/other", strings.NewReader(`{"a":1}`))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Signature", sign(`{"a":1}`, "explicit"))
		client.Do(request).AssertOK()
		queued.AssertPushedTimes[ProcessCall](2)
		client.AssertDatabaseCount("webhook_calls", 2)
	}
}

func TestQueuedJobCanRegisterOutsideAProcessor(t *testing.T) {
	job := wc.NewQueuedJob(func(call wc.WebhookCall) ProcessCall { return ProcessCall{Call: call} })
	client := app(t, wc.New(), laraveltest.Queue("database"), laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		options.Register = func(app *laravel.Registrar) error { job.Register(app); return nil }
	}))
	stored := wc.WebhookCall{Name: "standalone", URL: "/test", Headers: db.NewJSON(http.Header{}), Payload: db.NewJSON(map[string]any{})}
	if err := model.Create(client.Context(), &stored); err != nil {
		t.Fatal(err)
	}
	if err := job.Dispatch(client.Context(), stored); err != nil {
		t.Fatal(err)
	}
	client.Command("queue:work --stop-when-empty").AssertSuccessful()
	client.AssertDatabaseHas("webhook_calls", db.Values{"id": stored.ID, "name": "processed-standalone"})
}

func TestAttachmentsColumnPrecedesLegacyPayloadAndMalformedImportsFail(t *testing.T) {
	legacy := []wc.Attachment{{OriginalName: "legacy.txt", Content: []byte("legacy")}}
	stored := wc.WebhookCall{Payload: db.NewJSON(map[string]any{"attachments": legacy})}
	files, err := stored.GetAttachments()
	if err != nil || len(files) != 1 || string(files[0].Content) != "legacy" {
		t.Fatalf("legacy files = %+v, %v", files, err)
	}
	empty := db.NewJSON([]wc.Attachment{})
	stored.Attachments = &empty
	files, err = stored.GetAttachments()
	if err != nil || len(files) != 0 {
		t.Fatalf("column precedence = %+v, %v", files, err)
	}
	stored.Attachments = nil
	stored.Payload.V["attachments"] = "malformed"
	if _, err := stored.GetAttachments(); err == nil {
		t.Fatal("malformed legacy input accepted")
	}
}

func TestCancelledRequestCannotStoreOrDispatch(t *testing.T) {
	p := processor(wc.NewWebhookConfig("test", "secret"))
	client := app(t, packageFor(p))
	queued := queuetest.New(client)
	ctx, cancel := context.WithCancel(client.Context())
	cancel()
	r := web.NewRequest(httptest.NewRequest("POST", "/", strings.NewReader(`{"a":1}`)).WithContext(ctx))
	if _, err := p.Process(r); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request error = %v", err)
	}
	client.AssertDatabaseCount("webhook_calls", 0)
	queued.AssertNothingPushed()
}

func TestFormPayloadAndAllSupportedMethods(t *testing.T) {
	p := processor(wc.NewWebhookConfig("forms", "secret"))
	p.Config.StoreHeaders = []string{"*"}
	client := app(t, wc.New(func(cfg *wc.Config) {
		cfg.Endpoints = []wc.Endpoint{p.Endpoint("/forms", "get", "query", "post", "put", "patch", "delete")}
	}))
	queued := queuetest.New(client)
	for _, method := range []string{"GET", "QUERY", "POST", "PUT", "PATCH", "DELETE"} {
		body := "nested[key]=body&source=body"
		request := httptest.NewRequest(method, "/forms?source=query&repeated=a&repeated=b", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.Header.Set("Signature", sign(body, "secret"))
		client.Do(request).AssertOK()
	}
	stored := call(t, client)
	if stored.Payload.V["source"] != "body" || stored.Payload.V["nested"].(map[string]any)["key"] != "body" || !reflect.DeepEqual(stored.Payload.V["repeated"], []any{"a", "b"}) {
		t.Fatalf("form input = %+v", stored.Payload.V)
	}
	if stored.Headers.V.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Fatal("all headers not stored")
	}
	queued.AssertPushedTimes[ProcessCall](6)
}

func ExampleNew() {
	p := wc.NewProcessor(
		wc.NewWebhookConfig("default", ""),
		wc.DatabaseWebhookCallModel{},
		wc.NewQueuedJob(func(call wc.WebhookCall) ProcessCall {
			return ProcessCall{Call: call}
		}),
	)
	endpoint := p.Endpoint("/webhooks")
	pkg := wc.New(func(cfg *wc.Config) { cfg.Endpoints = []wc.Endpoint{endpoint} })
	_ = laravel.Options{Packages: []laravel.Package{pkg}}
	fmt.Println(endpoint.Path)
	// Output: /webhooks
}
