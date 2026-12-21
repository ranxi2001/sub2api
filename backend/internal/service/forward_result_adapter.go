package service

func AdaptOpenAIForwardResult(src *OpenAIForwardResult) *ForwardResult {
	if src == nil {
		return nil
	}
	tokenDetails := src.Usage.billingUsageTokens()
	return &ForwardResult{
		RequestID:        src.RequestID,
		UsageUnavailable: src.UsageUnavailable,
		UpstreamHeaders:  src.UpstreamHeaders,
		Usage: ClaudeUsage{
			InputTokens:              src.Usage.InputTokens,
			OutputTokens:             src.Usage.OutputTokens,
			CacheCreationInputTokens: src.Usage.CacheCreationInputTokens,
			CacheReadInputTokens:     src.Usage.CacheReadInputTokens,
			ImageInputTokens:         tokenDetails.ImageInputTokens,
			ImageCacheReadTokens:     tokenDetails.ImageCacheReadTokens,
			ImageOutputTokens:        src.Usage.ImageOutputTokens,
			AudioInputTokens:         tokenDetails.AudioInputTokens,
			AudioCacheReadTokens:     tokenDetails.AudioCacheReadTokens,
			AudioOutputTokens:        tokenDetails.AudioOutputTokens,
		},
		Model:                         src.Model,
		UpstreamModel:                 src.UpstreamModel,
		UpstreamResponseModel:         src.UpstreamResponseModel,
		UpstreamResponseModelConflict: src.UpstreamResponseModelConflict,
		UpstreamResponseServiceTier:   src.UpstreamResponseServiceTier,
		Stream:                        src.Stream,
		Duration:                      src.Duration,
		FirstTokenMs:                  src.FirstTokenMs,
		ClientDisconnect:              src.ClientDisconnect,
		ReasoningEffort:               src.ReasoningEffort,
		RequestedReasoningEffort:      src.RequestedReasoningEffort,
		ServiceTier:                   src.ServiceTier,
		SearchCount:                   src.SearchCount,
		AudioUsage:                    src.AudioUsage,
		// 生图计费字段：/v1/responses 是 token+图片混合计费端点，委派链产出的
		// 图片尺寸/数量必须随 usage 进入 generic 计费链（B2 扩展）。
		ImageCount:         src.ImageCount,
		ImageSize:          src.ImageSize,
		ImageInputSize:     src.ImageInputSize,
		ImageOutputSize:    src.ImageOutputSize,
		ImageOutputSizes:   src.ImageOutputSizes,
		ImageSizeSource:    src.ImageSizeSource,
		ImageSizeBreakdown: src.ImageSizeBreakdown,
	}
}
