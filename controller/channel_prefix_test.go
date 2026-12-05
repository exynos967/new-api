package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChannelModelPrefixLifecycleAndMultiChannelIsolation(t *testing.T) {
	db := setupModelListControllerTestDB(t)

	origMemCache := common.MemoryCacheEnabled
	origGroupRatio := ratio_setting.GroupRatio2JSONString()
	origGroupDisplay := ratio_setting.GroupDisplay2JSONString()
	origUsableGroups := setting.UserUsableGroups2JSONString()
	origModelRatio := ratio_setting.ModelRatio2JSONString()
	origCompRatio := ratio_setting.CompletionRatio2JSONString()
	t.Cleanup(func() {
		common.MemoryCacheEnabled = origMemCache
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(origGroupRatio))
		require.NoError(t, ratio_setting.UpdateGroupDisplayByJSONString(origGroupDisplay))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(origUsableGroups))
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(origModelRatio))
		require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(origCompRatio))
		model.InvalidatePricingCache()
	})

	common.MemoryCacheEnabled = true
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	require.NoError(t, ratio_setting.UpdateGroupDisplayByJSONString(`{"default":true}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default"}`))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o":1.25}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"gpt-4o":4}`))

	cursorPrefix := "cursor-"
	copilotPrefix := "copilot-"
	ideTag := "ide"

	chCursor := &model.Channel{
		Name:        "Cursor Channel",
		Type:        constant.ChannelTypeOpenAI,
		Key:         "sk-cursor",
		Status:      common.ChannelStatusEnabled,
		Models:      "gpt-4o",
		Group:       "default",
		ModelPrefix: &cursorPrefix,
		Tag:         &ideTag,
	}
	chCopilot := &model.Channel{
		Name:        "Copilot Channel",
		Type:        constant.ChannelTypeOpenAI,
		Key:         "sk-copilot",
		Status:      common.ChannelStatusEnabled,
		Models:      "gpt-4o",
		Group:       "default",
		ModelPrefix: &copilotPrefix,
		Tag:         &ideTag,
	}
	chPlain := &model.Channel{
		Name:   "Plain Channel",
		Type:   constant.ChannelTypeOpenAI,
		Key:    "sk-plain",
		Status: common.ChannelStatusEnabled,
		Models: "gpt-4o",
		Group:  "default",
	}

	require.NoError(t, chCursor.Insert())
	require.NoError(t, chCopilot.Insert())
	require.NoError(t, chPlain.Insert())
	model.InitChannelCache()
	model.InvalidatePricingCache()

	// 1. Verify abilities & cache route each prefixed model strictly to its own channel without interfering with plain gpt-4o.
	routedCursor, err := model.GetRandomSatisfiedChannel("default", "cursor-gpt-4o", 0)
	require.NoError(t, err)
	require.NotNil(t, routedCursor)
	require.Equal(t, chCursor.Id, routedCursor.Id)

	routedCopilot, err := model.GetRandomSatisfiedChannel("default", "copilot-gpt-4o", 0)
	require.NoError(t, err)
	require.NotNil(t, routedCopilot)
	require.Equal(t, chCopilot.Id, routedCopilot.Id)

	routedPlain, err := model.GetRandomSatisfiedChannel("default", "gpt-4o", 0)
	require.NoError(t, err)
	require.NotNil(t, routedPlain)
	require.Equal(t, chPlain.Id, routedPlain.Id)

	require.Equal(t, "gpt-4o", model.ResolvePrefixedBaseModel("cursor-gpt-4o"))
	require.Equal(t, "gpt-4o", model.ResolvePrefixedBaseModel("copilot-gpt-4o"))
	require.Equal(t, "", model.ResolvePrefixedBaseModel("gpt-4o"))

	// 2. Verify /api/pricing exposes all 3 models and prefixed ones inherit gpt-4o pricing & endpoints.
	pricingRec := httptest.NewRecorder()
	pricingCtx, _ := gin.CreateTestContext(pricingRec)
	pricingCtx.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
	GetPricing(pricingCtx)
	pricingPayload := decodePricingResponse(t, pricingRec)
	byName := pricingByModelName(pricingPayload.Data)
	require.Contains(t, byName, "gpt-4o")
	require.Contains(t, byName, "cursor-gpt-4o")
	require.Contains(t, byName, "copilot-gpt-4o")
	require.Equal(t, 1.25, byName["cursor-gpt-4o"].ModelRatio)
	require.Equal(t, 4.0, byName["cursor-gpt-4o"].CompletionRatio)
	require.NotEmpty(t, byName["cursor-gpt-4o"].SupportedEndpointTypes)

	// 3. Verify RetrieveModel resolves prefixed OpenAI model metadata.
	retrieveRec := httptest.NewRecorder()
	retrieveCtx, _ := gin.CreateTestContext(retrieveRec)
	retrieveCtx.Params = gin.Params{{Key: "model", Value: "cursor-gpt-4o"}}
	retrieveCtx.Request = httptest.NewRequest(http.MethodGet, "/v1/models/cursor-gpt-4o", nil)
	RetrieveModel(retrieveCtx, constant.ChannelTypeOpenAI)
	require.Equal(t, http.StatusOK, retrieveRec.Code)
	var retrieved dto.OpenAIModels
	require.NoError(t, common.Unmarshal(retrieveRec.Body.Bytes(), &retrieved))
	require.Equal(t, "cursor-gpt-4o", retrieved.Id)

	// 4. Verify partial UpdateChannel (without model_prefix) preserves existing model_prefix.
	patchRec := httptest.NewRecorder()
	patchCtx, _ := gin.CreateTestContext(patchRec)
	patchBody := bytes.NewBufferString(`{"id":1,"priority":10}`)
	patchCtx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/", patchBody)
	patchCtx.Request.Header.Set("Content-Type", "application/json")
	patchCtx.Set("role", common.RoleRootUser)
	UpdateChannel(patchCtx)
	require.Equal(t, http.StatusOK, patchRec.Code)
	var updatedCursor model.Channel
	require.NoError(t, db.First(&updatedCursor, chCursor.Id).Error)
	require.Equal(t, "cursor-", updatedCursor.GetModelPrefix())

	// 5. Verify EditTagChannels unifies prefix for tag "ide" and later clears it when model_prefix == "".
	tagRec := httptest.NewRecorder()
	tagCtx, _ := gin.CreateTestContext(tagRec)
	tagCtx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/tag", bytes.NewBufferString(`{"tag":"ide","model_prefix":"ide-"}`))
	tagCtx.Request.Header.Set("Content-Type", "application/json")
	EditTagChannels(tagCtx)
	require.Equal(t, http.StatusOK, tagRec.Code)

	routedUnified, err := model.GetRandomSatisfiedChannel("default", "ide-gpt-4o", 0)
	require.NoError(t, err)
	require.NotNil(t, routedUnified)
	oldCursorRouted, err := model.GetRandomSatisfiedChannel("default", "cursor-gpt-4o", 0)
	require.NoError(t, err)
	require.Nil(t, oldCursorRouted)

	// Clear prefix by tag
	clearTagRec := httptest.NewRecorder()
	clearTagCtx, _ := gin.CreateTestContext(clearTagRec)
	clearTagCtx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/tag", bytes.NewBufferString(`{"tag":"ide","model_prefix":""}`))
	clearTagCtx.Request.Header.Set("Content-Type", "application/json")
	EditTagChannels(clearTagCtx)
	require.Equal(t, http.StatusOK, clearTagRec.Code)
	clearedTagRouted, err := model.GetRandomSatisfiedChannel("default", "ide-gpt-4o", 0)
	require.NoError(t, err)
	require.Nil(t, clearedTagRouted)

	// 6. Verify BatchSetChannelPrefix sets and clears prefix on selected channel IDs.
	batchRec := httptest.NewRecorder()
	batchCtx, _ := gin.CreateTestContext(batchRec)
	batchCtx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/batch/prefix", bytes.NewBufferString(`{"ids":[1,2],"model_prefix":"team-"}`))
	batchCtx.Request.Header.Set("Content-Type", "application/json")
	BatchSetChannelPrefix(batchCtx)
	require.Equal(t, http.StatusOK, batchRec.Code)

	routedTeam, err := model.GetRandomSatisfiedChannel("default", "team-gpt-4o", 0)
	require.NoError(t, err)
	require.NotNil(t, routedTeam)

	batchClearRec := httptest.NewRecorder()
	batchClearCtx, _ := gin.CreateTestContext(batchClearRec)
	batchClearCtx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/batch/prefix", bytes.NewBufferString(`{"ids":[1,2],"model_prefix":""}`))
	batchClearCtx.Request.Header.Set("Content-Type", "application/json")
	BatchSetChannelPrefix(batchClearCtx)
	require.Equal(t, http.StatusOK, batchClearRec.Code)

	routedTeamAfterClear, err := model.GetRandomSatisfiedChannel("default", "team-gpt-4o", 0)
	require.NoError(t, err)
	require.Nil(t, routedTeamAfterClear)
}
