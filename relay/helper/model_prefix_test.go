package helper

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestModelMappedHelperStripsChannelPrefixAndChainsMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("strips prefix when no model_mapping", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		common.SetContextKey(c, constant.ContextKeyChannelModelPrefix, "cursor-")
		req := &dto.GeneralOpenAIRequest{Model: "cursor-gpt-4o"}
		info := &relaycommon.RelayInfo{OriginModelName: "cursor-gpt-4o"}

		require.NoError(t, ModelMappedHelper(c, info, req))
		require.Equal(t, "cursor-gpt-4o", info.OriginModelName)
		require.Equal(t, "cursor-gpt-4o", info.ClientModelName)
		require.Equal(t, "gpt-4o", info.UpstreamModelName)
		require.Equal(t, "gpt-4o", req.Model)
		require.True(t, info.IsModelMapped)
	})

	t.Run("strips prefix then chains base model_mapping", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		common.SetContextKey(c, constant.ContextKeyChannelModelPrefix, "cursor-")
		c.Set("model_mapping", `{"gpt-4o":"gpt-4o-2024-08-06"}`)
		req := &dto.GeneralOpenAIRequest{Model: "cursor-gpt-4o"}
		info := &relaycommon.RelayInfo{OriginModelName: "cursor-gpt-4o"}

		require.NoError(t, ModelMappedHelper(c, info, req))
		require.Equal(t, "cursor-gpt-4o", info.OriginModelName)
		require.Equal(t, "gpt-4o-2024-08-06", info.UpstreamModelName)
		require.Equal(t, "gpt-4o-2024-08-06", req.Model)
		require.True(t, info.IsModelMapped)
	})

	t.Run("explicit prefixed key in model_mapping takes precedence over prefix strip", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		common.SetContextKey(c, constant.ContextKeyChannelModelPrefix, "cursor-")
		c.Set("model_mapping", `{"cursor-gpt-4o":"gpt-4o-mini","gpt-4o":"gpt-4o-2024-08-06"}`)
		req := &dto.GeneralOpenAIRequest{Model: "cursor-gpt-4o"}
		info := &relaycommon.RelayInfo{OriginModelName: "cursor-gpt-4o"}

		require.NoError(t, ModelMappedHelper(c, info, req))
		require.Equal(t, "gpt-4o-mini", info.UpstreamModelName)
		require.Equal(t, "gpt-4o-mini", req.Model)
		require.True(t, info.IsModelMapped)
	})

	t.Run("strips prefix only once when base model shares prefix characters", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		common.SetContextKey(c, constant.ContextKeyChannelModelPrefix, "gpt-")
		req := &dto.GeneralOpenAIRequest{Model: "gpt-gpt-4o"}
		info := &relaycommon.RelayInfo{OriginModelName: "gpt-gpt-4o"}

		require.NoError(t, ModelMappedHelper(c, info, req))
		require.Equal(t, "gpt-4o", info.UpstreamModelName)
		require.Equal(t, "gpt-4o", req.Model)
		require.True(t, info.IsModelMapped)
	})

	t.Run("unprefixed channel leaves model untouched", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		req := &dto.GeneralOpenAIRequest{Model: "gpt-4o"}
		info := &relaycommon.RelayInfo{OriginModelName: "gpt-4o"}

		require.NoError(t, ModelMappedHelper(c, info, req))
		require.Equal(t, "gpt-4o", info.UpstreamModelName)
		require.Equal(t, "gpt-4o", req.Model)
		require.False(t, info.IsModelMapped)
	})
}

func TestModelPriceHelperInheritsBaseModelAndSupportsPrefixedOverride(t *testing.T) {
	gin.SetMode(gin.TestMode)

	origModelRatio := ratio_setting.ModelRatio2JSONString()
	origCompRatio := ratio_setting.CompletionRatio2JSONString()
	origSelfUse := operation_setting.SelfUseModeEnabled
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(origModelRatio))
		require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(origCompRatio))
		operation_setting.SelfUseModeEnabled = origSelfUse
	})

	// Enable SelfUseModeEnabled to verify unconfigured prefixed model still inherits base model ratio instead of 37.5 fallback.
	operation_setting.SelfUseModeEnabled = true
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"prefix-base-model":2.5}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"prefix-base-model":4.0}`))

	newCtx := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Set("group", "default")
		common.SetContextKey(c, constant.ContextKeyChannelModelPrefix, "cursor-")
		return c
	}

	info := &relaycommon.RelayInfo{
		OriginModelName: "cursor-prefix-base-model",
		UserGroup:       "default",
		UsingGroup:      "default",
	}
	priceData, err := ModelPriceHelper(newCtx(), info, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	require.Equal(t, 2.5, priceData.ModelRatio)
	require.Equal(t, 4.0, priceData.CompletionRatio)

	// Explicit override for prefixed model takes priority over base model.
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"prefix-base-model":2.5,"cursor-prefix-base-model":6.0}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"prefix-base-model":4.0,"cursor-prefix-base-model":3.0}`))

	priceDataOverride, err := ModelPriceHelper(newCtx(), info, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	require.Equal(t, 6.0, priceDataOverride.ModelRatio)
	require.Equal(t, 3.0, priceDataOverride.CompletionRatio)
}
