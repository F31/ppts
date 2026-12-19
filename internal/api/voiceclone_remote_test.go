package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/gateway"
	"github.com/F31/ppts/internal/integrations/customhttp"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/integrations/tts"
)

func testCloneTTSOptions() *customhttp.Config {
	opts := customhttp.DefaultTTS()
	opts.ClonePath = "/v1/uploads/audio/voice"
	opts.CloneMethod = "POST"
	opts.CloneRequestTemplate = customhttp.DefaultCloneTemplate
	opts.CloneFileField = "file"
	opts.CloneResponsePath = "uri"
	return &opts
}

func newVoiceCloneTestStore(t *testing.T) app.VoiceCloneStore {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE voice_clones (
		id TEXT NOT NULL, tenant_id TEXT NOT NULL, owner_user_id TEXT NOT NULL,
		name TEXT NOT NULL, note TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
		ref_text TEXT NOT NULL DEFAULT '', sample_key TEXT NOT NULL DEFAULT '',
		remote_voice_id TEXT NOT NULL DEFAULT '',
		gateway_name TEXT NOT NULL DEFAULT '', protocol TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'ready', usage_count INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
		PRIMARY KEY (tenant_id, id)
	)`); err != nil {
		t.Fatal(err)
	}
	return app.NewSQLiteVoiceCloneStore(db)
}

func cloneTestWAV() []byte {
	const sr = 16000
	n := sr / 5 // 0.2s
	dataSize := uint32(n * 2)
	out := make([]byte, 44+dataSize)
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], 36+dataSize)
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1)
	binary.LittleEndian.PutUint16(out[22:24], 1)
	binary.LittleEndian.PutUint32(out[24:28], sr)
	binary.LittleEndian.PutUint32(out[28:32], sr*2)
	binary.LittleEndian.PutUint16(out[32:34], 2)
	binary.LittleEndian.PutUint16(out[34:36], 16)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], dataSize)
	return out
}

func cloneCreateRequest(t *testing.T, fields map[string]string, audio []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	part, err := mw.CreateFormFile("sample", "sample.wav")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(audio); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/voice-clones", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req.WithContext(context.WithValue(req.Context(), principalKey{}, Principal{TenantID: "tenant-1", UserID: "user-1"}))
}

func TestVoiceCloneCapabilityModes(t *testing.T) {
	store := &transcribeGatewayStore{fakeGatewayStore: newFakeGatewayStore()}
	deps := voiceCloneDeps{gateways: store}
	if c := deps.cloneCapability(context.Background(), "tenant-1"); c.Supported {
		t.Fatalf("no gateway should not be supported: %+v", c)
	}

	store.cfgs = map[gateway.Kind]*gateway.Config{
		gateway.KindTTS: {Provider: gateway.ProviderCustomHTTP, BaseURL: "https://tts.example", APIKey: "k", Model: "FunAudioLLM/CosyVoice2-0.5B", Options: testCloneTTSOptions()},
	}
	c := deps.cloneCapability(context.Background(), "tenant-1")
	if !c.Supported || c.Provider != gateway.ProviderCustomHTTP || c.Mode != "remote" {
		t.Fatalf("custom_http with clonePath capability = %+v", c)
	}

	store.cfgs[gateway.KindTTS] = &gateway.Config{Provider: gateway.ProviderCosyVoice, BaseURL: "http://127.0.0.1:50000"}
	c = deps.cloneCapability(context.Background(), "tenant-1")
	if !c.Supported || c.Mode != "zero_shot" {
		t.Fatalf("cosyvoice capability = %+v", c)
	}

	store.cfgs[gateway.KindTTS] = &gateway.Config{Provider: gateway.ProviderCustomHTTP, BaseURL: "https://api.example.com", APIKey: "k"}
	c = deps.cloneCapability(context.Background(), "tenant-1")
	if c.Supported || c.Provider != gateway.ProviderCustomHTTP {
		t.Fatalf("generic custom_http gateway capability = %+v", c)
	}
}

func TestVoiceCloneRemoteCreateAndPreview(t *testing.T) {
	const remoteURI = "speech:ppts-abc:FunAudioLLM/CosyVoice2-0.5B:deadbeef"
	var uploadPath, uploadName, uploadText, uploadModel string
	var uploadAudio []byte
	var speechVoice string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/uploads/audio/voice":
			uploadPath = r.URL.Path
			mr, err := r.MultipartReader()
			if err != nil {
				t.Errorf("multipart: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			for {
				part, err := mr.NextPart()
				if err != nil {
					break
				}
				data, _ := io.ReadAll(part)
				switch part.FormName() {
				case "customName":
					uploadName = string(data)
				case "text":
					uploadText = string(data)
				case "model":
					uploadModel = string(data)
				case "file":
					uploadAudio = data
				}
				_ = part.Close()
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"uri":"`+remoteURI+`"}`)
		case "/v1/audio/speech":
			var body struct {
				Voice string `json:"voice"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			speechVoice = body.Voice
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(cloneTestWAV())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	provider := tts.NewCustomHTTPProvider(tts.CustomHTTPConfig{
		BaseURL: srv.URL, APIKey: "sk-test", Model: "FunAudioLLM/CosyVoice2-0.5B", Options: testCloneTTSOptions(),
	})
	store := newVoiceCloneTestStore(t)
	objects := objectstore.NewLocal(t.TempDir(), make([]byte, 32))
	deps := voiceCloneDeps{store: store, objects: objects, provider: provider}

	audio := cloneTestWAV()
	req := cloneCreateRequest(t, map[string]string{
		"name": "我的声音", "refText": "你好，这是一段参考文本。", "model": "FunAudioLLM/CosyVoice2-0.5B",
	}, audio)
	rr := httptest.NewRecorder()
	voiceCloneCreate(rr, req, deps)
	if rr.Code != http.StatusOK {
		t.Fatalf("create status = %d body=%s", rr.Code, rr.Body.String())
	}
	var out struct {
		Clone app.VoiceClone `json:"clone"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Clone.RemoteVoiceID != remoteURI {
		t.Fatalf("remoteVoiceId = %q", out.Clone.RemoteVoiceID)
	}
	if out.Clone.Model != "FunAudioLLM/CosyVoice2-0.5B" {
		t.Fatalf("model = %q", out.Clone.Model)
	}
	if uploadPath != "/v1/uploads/audio/voice" || !strings.HasPrefix(uploadName, "ppts-") {
		t.Fatalf("upload path=%q name=%q", uploadPath, uploadName)
	}
	if uploadText != "你好，这是一段参考文本。" || uploadModel != "FunAudioLLM/CosyVoice2-0.5B" {
		t.Fatalf("upload text=%q model=%q", uploadText, uploadModel)
	}
	if !bytes.Equal(uploadAudio, audio) {
		t.Fatal("uploaded sample audio mismatch")
	}

	previewReq := httptest.NewRequest(http.MethodPost, "/api/voice-clones/"+out.Clone.ID+"/preview", strings.NewReader(`{"text":"你好"}`))
	previewReq.SetPathValue("id", out.Clone.ID)
	previewReq = previewReq.WithContext(context.WithValue(previewReq.Context(), principalKey{}, Principal{TenantID: "tenant-1", UserID: "user-1"}))
	pr := httptest.NewRecorder()
	voiceClonePreview(pr, previewReq, deps)
	if pr.Code != http.StatusOK {
		t.Fatalf("preview status = %d body=%s", pr.Code, pr.Body.String())
	}
	if speechVoice != remoteURI {
		t.Fatalf("speech voice = %q want remote uri", speechVoice)
	}
}

func TestVoiceCloneCreateRejectsUnsupportedGateway(t *testing.T) {
	store := newVoiceCloneTestStore(t)
	objects := objectstore.NewLocal(t.TempDir(), make([]byte, 32))
	deps := voiceCloneDeps{store: store, objects: objects, provider: tts.NewFakeProvider()}
	rr := httptest.NewRecorder()
	voiceCloneCreate(rr, cloneCreateRequest(t, map[string]string{
		"name": "我的声音", "refText": "你好，这是一段参考文本。",
	}, cloneTestWAV()), deps)
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "clone_unsupported") {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	list, err := store.List(context.Background(), "tenant-1", "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("unsupported clone must not be persisted: %+v", list)
	}
}

type cloneCapabilityGatewayStore struct {
	*fakeGatewayStore
	defaults map[gateway.Kind]*gateway.Config
}

func (s *cloneCapabilityGatewayStore) Resolve(_ context.Context, _ string, kind gateway.Kind) (*gateway.Config, error) {
	if cfg, ok := s.defaults[kind]; ok && cfg != nil {
		return cfg, nil
	}
	return nil, gateway.ErrNotFound
}

func TestVoiceCloneCapabilityListsSelectableGateways(t *testing.T) {
	gws := newFakeGatewayStore()
	gws.rows[gwKey("tenant-1", "default-generic", "tts")] = &gateway.Gateway{
		TenantID: "tenant-1", Name: "default-generic", Kind: gateway.KindTTS,
		Provider: gateway.ProviderCustomHTTP, BaseURL: "https://api.example.com",
		Model: "tts-default", Enabled: true, IsDefault: true,
	}
	gws.rows[gwKey("tenant-1", "sf-clone", "tts")] = &gateway.Gateway{
		TenantID: "tenant-1", Name: "sf-clone", Kind: gateway.KindTTS,
		Provider: gateway.ProviderCustomHTTP, BaseURL: "https://api.siliconflow.cn",
		Options: testCloneTTSOptions(), Model: "FunAudioLLM/CosyVoice2-0.5B", Enabled: true,
	}
	// 被租户同名行遮挡的平台克隆网关不能出现在可选列表里。
	gws.rows[gwKey(gateway.PlatformTenantID, "shadowed", "tts")] = &gateway.Gateway{
		TenantID: gateway.PlatformTenantID, Name: "shadowed", Kind: gateway.KindTTS,
		Provider: gateway.ProviderCustomHTTP, BaseURL: "https://api.siliconflow.cn", Options: testCloneTTSOptions(), Enabled: true,
	}
	gws.rows[gwKey("tenant-1", "shadowed", "tts")] = &gateway.Gateway{
		TenantID: "tenant-1", Name: "shadowed", Kind: gateway.KindTTS,
		Provider: gateway.ProviderCustomHTTP, BaseURL: "https://api.example.com", Enabled: true,
	}
	store := &cloneCapabilityGatewayStore{
		fakeGatewayStore: gws,
		defaults: map[gateway.Kind]*gateway.Config{
			gateway.KindTTS: {Name: "default-generic", Provider: gateway.ProviderCustomHTTP, BaseURL: "https://api.example.com", Model: "tts-default", APIKey: "k"},
		},
	}
	capView := voiceCloneDeps{gateways: store}.cloneCapability(context.Background(), "tenant-1")
	if !capView.Supported {
		t.Fatalf("non-default clone gateway should make capability supported: %+v", capView)
	}
	if len(capView.Gateways) != 1 || capView.Gateways[0].Name != "sf-clone" || capView.Gateways[0].Mode != "remote" {
		t.Fatalf("gateways = %+v", capView.Gateways)
	}
	if capView.Gateways[0].IsDefault {
		t.Fatalf("non-default clone gateway marked default: %+v", capView.Gateways[0])
	}
}

func TestVoiceCloneCreateAndPreviewUseBoundGateway(t *testing.T) {
	const remoteURI = "speech:ppts-bound:FunAudioLLM/CosyVoice2-0.5B:beef"
	var uploads, speechVoice int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/uploads/audio/voice":
			uploads++
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"uri":"`+remoteURI+`"}`)
		case "/v1/audio/speech":
			speechVoice++
			var body struct {
				Voice string `json:"voice"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Voice != remoteURI {
				t.Errorf("speech voice = %q, want remote uri", body.Voice)
			}
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(cloneTestWAV())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	gws := newFakeGatewayStore()
	gws.rows[gwKey("tenant-1", "clone-gw", "tts")] = &gateway.Gateway{
		TenantID: "tenant-1", Name: "clone-gw", Kind: gateway.KindTTS,
		Provider: gateway.ProviderCustomHTTP, BaseURL: srv.URL, Model: "FunAudioLLM/CosyVoice2-0.5B",
		Options: testCloneTTSOptions(), Enabled: true, IsDefault: true,
	}
	gws.rows[gwKey("tenant-1", "other-gw", "tts")] = &gateway.Gateway{
		TenantID: "tenant-1", Name: "other-gw", Kind: gateway.KindTTS,
		Provider: gateway.ProviderCustomHTTP, BaseURL: srv.URL, Model: "other-model", Enabled: true,
	}

	store := newVoiceCloneTestStore(t)
	objects := objectstore.NewLocal(t.TempDir(), make([]byte, 32))
	deps := voiceCloneDeps{store: store, objects: objects, gateways: gws}
	req := cloneCreateRequest(t, map[string]string{
		"name": "绑定网关音色", "refText": "你好，这是一段绑定网关的参考文本。",
		"model": "other-model", "gateway": "clone-gw",
	}, cloneTestWAV())
	rr := httptest.NewRecorder()
	voiceCloneCreate(rr, req, deps)
	if rr.Code != http.StatusOK {
		t.Fatalf("create status = %d body=%s", rr.Code, rr.Body.String())
	}
	var out struct {
		Clone app.VoiceClone `json:"clone"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Clone.GatewayName != "clone-gw" || out.Clone.Protocol != gateway.ProviderCustomHTTP {
		t.Fatalf("clone binding = %q/%q, want clone-gw/custom_http", out.Clone.GatewayName, out.Clone.Protocol)
	}
	if out.Clone.RemoteVoiceID != remoteURI || uploads != 1 {
		t.Fatalf("remote=%q uploads=%d", out.Clone.RemoteVoiceID, uploads)
	}

	previewReq := httptest.NewRequest(http.MethodPost, "/api/voice-clones/"+out.Clone.ID+"/preview", strings.NewReader(`{"text":"你好"}`))
	previewReq.SetPathValue("id", out.Clone.ID)
	previewReq = previewReq.WithContext(context.WithValue(previewReq.Context(), principalKey{}, Principal{TenantID: "tenant-1", UserID: "user-1"}))
	pr := httptest.NewRecorder()
	voiceClonePreview(pr, previewReq, deps)
	if pr.Code != http.StatusOK {
		t.Fatalf("preview status = %d body=%s", pr.Code, pr.Body.String())
	}
	if speechVoice != 1 {
		t.Fatalf("speech calls = %d", speechVoice)
	}

	// 绑定网关被删除后，试听必须明确报绑定网关不可用，而不是串到别的网关合成。
	delete(gws.rows, gwKey("tenant-1", "clone-gw", "tts"))
	pr = httptest.NewRecorder()
	voiceClonePreview(pr, previewReq, deps)
	if pr.Code != http.StatusBadGateway || !strings.Contains(pr.Body.String(), "clone_gateway_unavailable") {
		t.Fatalf("preview after gateway removed: status=%d body=%s", pr.Code, pr.Body.String())
	}
}
