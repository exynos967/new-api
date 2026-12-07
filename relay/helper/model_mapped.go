package helper

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	basecommon "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func ModelMappedHelper(c *gin.Context, info *common.RelayInfo, request dto.Request) error {
	if info.ChannelMeta == nil {
		info.ChannelMeta = &common.ChannelMeta{}
	}
	if info.ClientModelName == "" {
		info.ClientModelName = info.OriginModelName
	} else {
		info.OriginModelName = info.ClientModelName
	}
	info.UpstreamModelName = info.OriginModelName
	info.IsModelMapped = false
	info.ModelMappingTargetName = ""
	info.ModelMappingBypassed = false
	common.SetRelayInfo(c, info)

	isResponsesCompact := info.RelayMode == relayconstant.RelayModeResponsesCompact
	originModelName := info.OriginModelName
	mappingModelName := originModelName
	if isResponsesCompact && strings.HasSuffix(originModelName, ratio_setting.CompactModelSuffix) {
		mappingModelName = strings.TrimSuffix(originModelName, ratio_setting.CompactModelSuffix)
	}

	var modelMap map[string]string
	modelMapping := c.GetString("model_mapping")
	if modelMapping != "" && modelMapping != "{}" {
		modelMap = make(map[string]string)
		err := basecommon.Unmarshal([]byte(modelMapping), &modelMap)
		if err != nil {
			return fmt.Errorf("unmarshal_model_mapping_failed")
		}
	}

	// Strip channel model_prefix before model_mapping unless model_mapping explicitly keys on the prefixed name.
	hasDirectMapping := false
	if len(modelMap) > 0 {
		if target, exists := modelMap[mappingModelName]; exists && target != "" {
			hasDirectMapping = true
		}
	}
	if !hasDirectMapping {
		if modelPrefix := strings.TrimSpace(c.GetString(string(constant.ContextKeyChannelModelPrefix))); modelPrefix != "" && strings.HasPrefix(mappingModelName, modelPrefix) {
			if stripped := strings.TrimPrefix(mappingModelName, modelPrefix); stripped != "" {
				mappingModelName = stripped
				info.UpstreamModelName = stripped
				info.ModelMappingTargetName = stripped
				info.IsModelMapped = true
			}
		}
	}

	// map model name
	if len(modelMap) > 0 {
		// 支持链式模型重定向，最终使用链尾的模型
		currentModel := mappingModelName
		visitedModels := map[string]bool{
			currentModel: true,
		}
		for {
			if mappedModel, exists := modelMap[currentModel]; exists && mappedModel != "" {
				// 模型重定向循环检测，避免无限循环
				if visitedModels[mappedModel] {
					if mappedModel == currentModel {
						if currentModel == info.OriginModelName {
							info.IsModelMapped = false
							return nil
						} else {
							info.IsModelMapped = true
							break
						}
					}
					return errors.New("model_mapping_contains_cycle")
				}
				visitedModels[mappedModel] = true
				currentModel = mappedModel
				info.IsModelMapped = true
			} else {
				break
			}
		}
		if info.IsModelMapped {
			info.UpstreamModelName = currentModel
			info.ModelMappingTargetName = currentModel
		}
	}

	if isResponsesCompact {
		finalUpstreamModelName := mappingModelName
		if info.IsModelMapped && info.UpstreamModelName != "" {
			finalUpstreamModelName = info.UpstreamModelName
		}
		info.UpstreamModelName = finalUpstreamModelName
		info.OriginModelName = ratio_setting.WithCompactModelSuffix(finalUpstreamModelName)
	}
	if request != nil {
		request.SetModelName(info.UpstreamModelName)
	}
	return nil
}

// ResolvePassThroughPrefixTargetModel returns the stripped/mapped upstream model name when
// the selected channel configures a non-empty model_prefix. Returns ("", false) with zero
// allocations for unprefixed channels so existing pass-through behavior remains untouched.
func ResolvePassThroughPrefixTargetModel(c *gin.Context, info *common.RelayInfo) (string, bool) {
	if c == nil || info == nil {
		return "", false
	}
	modelPrefix := strings.TrimSpace(c.GetString(string(constant.ContextKeyChannelModelPrefix)))
	if modelPrefix == "" || !info.IsModelMapped || info.UpstreamModelName == "" {
		return "", false
	}
	return info.UpstreamModelName, true
}

// RewritePassThroughJSONModelPrefix rewrites only the top-level JSON "model" string field
// when a channel model_prefix is active, preserving every other field byte-for-byte and
// returning a new slice so cached BodyStorage remains untouched for multi-channel retries.
func RewritePassThroughJSONModelPrefix(c *gin.Context, info *common.RelayInfo, raw []byte) ([]byte, bool) {
	targetModel, ok := ResolvePassThroughPrefixTargetModel(c, info)
	if !ok || len(raw) == 0 {
		return raw, false
	}
	cur := gjson.GetBytes(raw, "model")
	if cur.Type != gjson.String || cur.Str == "" || cur.Str == targetModel {
		return raw, false
	}
	rewritten, err := sjson.SetBytes(raw, "model", targetModel)
	if err != nil {
		return raw, false
	}
	return rewritten, true
}

// PreparePassThroughJSONBody prepares the upstream reader and raw byte snapshot for JSON
// pass-through handlers. Unprefixed channels keep the zero-copy ReaderOnly fast path.
func PreparePassThroughJSONBody(c *gin.Context, info *common.RelayInfo, storage basecommon.BodyStorage) (io.Reader, []byte, error) {
	if _, hasPrefix := ResolvePassThroughPrefixTargetModel(c, info); !hasPrefix {
		info.MarkModelMappingBypassed()
		upstreamBytes, _ := storage.Bytes()
		return basecommon.ReaderOnly(storage), upstreamBytes, nil
	}
	rawBytes, err := storage.Bytes()
	if err != nil {
		return nil, nil, err
	}
	if rewritten, ok := RewritePassThroughJSONModelPrefix(c, info, rawBytes); ok {
		return bytes.NewReader(rewritten), rewritten, nil
	}
	return basecommon.ReaderOnly(storage), rawBytes, nil
}
