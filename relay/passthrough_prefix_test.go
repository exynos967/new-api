package relay

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPassThroughStripsChannelModelPrefixAcrossProtocols(t *testing.T) {
	gin.SetMode(gin.TestMode)
	settings := model_setting.GetGlobalSettings()
	prevGlobalPT := settings.PassThroughRequestEnabled
	t.Cleanup(func() {
		settings.PassThroughRequestEnabled = prevGlobalPT
	})
	settings.PassThroughRequestEnabled = false

	t.Run("openai chat passthrough strips model_prefix and keeps unknown fields", func(t *testing.T) {
		var gotBody []byte
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"probe stop"}}`)
		}))
		defer upstream.Close()

		rawBody := `{"model":"agy-gpt-4o","messages":[{"role":"user","content":"hi"}],"vendor_extra":{"trace_id":9007199254740993}}`
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(rawBody))
		c.Request.Header.Set("Content-Type", "application/json")
		defer common.CleanupBodyStorage(c)

		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "sk-test")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy-gpt-4o")
		common.SetContextKey(c, constant.ContextKeyChannelModelPrefix, "agy-")
		common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: true})

		req, err := helper.GetAndValidateRequest(c, types.RelayFormatOpenAI)
		require.NoError(t, err)
		info := &relaycommon.RelayInfo{
			Request:         req,
			OriginModelName: "agy-gpt-4o",
			RelayFormat:     types.RelayFormatOpenAI,
			RelayMode:       relayconstant.RelayModeChatCompletions,
			RequestURLPath:  "/v1/chat/completions",
			StartTime:       time.Now(),
			DisablePing:     true,
		}
		apiErr := TextHelper(c, info)
		require.NotNil(t, apiErr)
		require.Equal(t, "gpt-4o", gjson.GetBytes(gotBody, "model").String())
		require.Equal(t, "9007199254740993", gjson.GetBytes(gotBody, "vendor_extra.trace_id").Raw)

		// Verify cached BodyStorage was not mutated (safe for multi-channel retry).
		storage, err := common.GetBodyStorage(c)
		require.NoError(t, err)
		storedBytes, err := storage.Bytes()
		require.NoError(t, err)
		require.Equal(t, rawBody, string(storedBytes))
	})

	t.Run("openai responses and claude passthrough strip model_prefix", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			path        string
			channelType int
			format      types.RelayFormat
			mode        int
			rawBody     string
			wantModel   string
			run         func(*gin.Context, *relaycommon.RelayInfo) *types.NewAPIError
		}{
			{
				name:        "responses",
				path:        "/v1/responses",
				channelType: constant.ChannelTypeOpenAI,
				format:      types.RelayFormatOpenAIResponses,
				mode:        relayconstant.RelayModeResponses,
				rawBody:     `{"model":"agy-gpt-5","input":"hi","custom_passthrough":true}`,
				wantModel:   "gpt-5",
				run:         ResponsesHelper,
			},
			{
				name:        "claude",
				path:        "/v1/messages",
				channelType: constant.ChannelTypeAnthropic,
				format:      types.RelayFormatClaude,
				mode:        relayconstant.Path2RelayMode("/v1/messages"),
				rawBody:     `{"model":"agy-claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}],"custom_passthrough":true}`,
				wantModel:   "claude-sonnet-4-5",
				run:         ClaudeHelper,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var gotBody []byte
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					gotBody, _ = io.ReadAll(r.Body)
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"probe stop"}}`)
				}))
				defer upstream.Close()

				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.rawBody))
				c.Request.Header.Set("Content-Type", "application/json")
				defer common.CleanupBodyStorage(c)

				common.SetContextKey(c, constant.ContextKeyChannelType, tc.channelType)
				common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
				common.SetContextKey(c, constant.ContextKeyChannelKey, "sk-test")
				common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy-"+tc.wantModel)
				common.SetContextKey(c, constant.ContextKeyChannelModelPrefix, "agy-")
				common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: true})

				req, err := helper.GetAndValidateRequest(c, tc.format)
				require.NoError(t, err)
				info := &relaycommon.RelayInfo{
					Request:         req,
					OriginModelName: "agy-" + tc.wantModel,
					RelayFormat:     tc.format,
					RelayMode:       tc.mode,
					RequestURLPath:  tc.path,
					StartTime:       time.Now(),
					DisablePing:     true,
				}
				apiErr := tc.run(c, info)
				require.NotNil(t, apiErr)
				require.Equal(t, tc.wantModel, gjson.GetBytes(gotBody, "model").String())
				require.True(t, gjson.GetBytes(gotBody, "custom_passthrough").Bool())
			})
		}
	})

	t.Run("gemini native passthrough strips prefix in URL without injecting model into JSON body", func(t *testing.T) {
		var gotPath string
		var gotBody []byte
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":400,"message":"probe stop"}}`)
		}))
		defer upstream.Close()

		rawBody := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/agy-gemini-2.5-pro:generateContent", strings.NewReader(rawBody))
		c.Request.Header.Set("Content-Type", "application/json")
		defer common.CleanupBodyStorage(c)

		f := false
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "gem-key")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy-gemini-2.5-pro")
		common.SetContextKey(c, constant.ContextKeyChannelModelPrefix, "agy-")
		common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: true})
		common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{RemoveGifImagesEnabled: &f})

		req, err := helper.GetAndValidateRequest(c, types.RelayFormatGemini)
		require.NoError(t, err)
		info := &relaycommon.RelayInfo{
			Request:         req,
			OriginModelName: "agy-gemini-2.5-pro",
			RelayFormat:     types.RelayFormatGemini,
			RelayMode:       relayconstant.RelayModeGemini,
			RequestURLPath:  "/v1beta/models/agy-gemini-2.5-pro:generateContent",
			StartTime:       time.Now(),
			DisablePing:     true,
		}
		apiErr := GeminiHelper(c, info)
		require.NotNil(t, apiErr)
		require.Contains(t, gotPath, "/models/gemini-2.5-pro:generateContent")
		require.Equal(t, rawBody, string(gotBody))
	})

	t.Run("image edit multipart passthrough strips prefix while preserving boundary and extra fields", func(t *testing.T) {
		var gotCT string
		var gotBody []byte
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotCT = r.Header.Get("Content-Type")
			gotBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"probe stop"}}`)
		}))
		defer upstream.Close()

		var mpBuf bytes.Buffer
		mpWriter := multipart.NewWriter(&mpBuf)
		origBoundary := mpWriter.Boundary()
		require.NoError(t, mpWriter.WriteField("model", "agy-gpt-image-1"))
		require.NoError(t, mpWriter.WriteField("prompt", "draw a cat"))
		require.NoError(t, mpWriter.WriteField("custom_field", "keep_me"))
		fw, err := mpWriter.CreateFormFile("image", "cat.png")
		require.NoError(t, err)
		_, _ = fw.Write([]byte("PNGDATA"))
		require.NoError(t, mpWriter.Close())

		origCT := mpWriter.FormDataContentType()
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(mpBuf.Bytes()))
		c.Request.Header.Set("Content-Type", origCT)
		defer common.CleanupBodyStorage(c)

		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "sk-test")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy-gpt-image-1")
		common.SetContextKey(c, constant.ContextKeyChannelModelPrefix, "agy-")
		common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: true})

		req, err := helper.GetAndValidateRequest(c, types.RelayFormatOpenAIImage)
		require.NoError(t, err)
		info := &relaycommon.RelayInfo{
			Request:         req,
			OriginModelName: "agy-gpt-image-1",
			RelayFormat:     types.RelayFormatOpenAIImage,
			RelayMode:       relayconstant.RelayModeImagesEdits,
			RequestURLPath:  "/v1/images/edits",
			StartTime:       time.Now(),
		}
		apiErr := ImageHelper(c, info)
		require.NotNil(t, apiErr)
		require.Equal(t, origCT, gotCT)
		require.Equal(t, origCT, c.Request.Header.Get("Content-Type"))

		_, params, err := mime.ParseMediaType(gotCT)
		require.NoError(t, err)
		require.Equal(t, origBoundary, params["boundary"])
		parsedForm, err := multipart.NewReader(bytes.NewReader(gotBody), origBoundary).ReadForm(1 << 20)
		require.NoError(t, err)
		defer parsedForm.RemoveAll()
		require.Equal(t, []string{"gpt-image-1"}, parsedForm.Value["model"])
		require.Equal(t, []string{"keep_me"}, parsedForm.Value["custom_field"])
	})
}
