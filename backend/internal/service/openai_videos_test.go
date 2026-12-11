//go:build unit

package service

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"mime/multipart"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIVideoRequestValidation(t *testing.T) {
	for _, body := range []string{
		`{`,
		"[]",
		`{"model":1,"seconds":5}`,
		`{"model":"example","seconds":0}`,
		`{"model":"example","seconds":1.2}`,
		`{"model":"example","seconds":-2}`,
		`{"model":"example","seconds":5,"duration":6}`,
		`{"model":"example","seconds":5,"n":2}`,
		`{"model":"example","seconds":5,"seconds":30}`,
		`{"model":"example","model":"other","seconds":5}`,
		`{"model":"example","Model":"other","seconds":5}`,
	} {
		_, err := ParseOpenAIVideoRequest("application/json", []byte(body))
		require.Error(t, err, body)
	}
	info, err := ParseOpenAIVideoRequest("application/json", []byte(`{"model":"example","prompt":"waves","duration":"30","size":"720x1280","metadata":{"content":[{"image_url":"https://example.com/ref.png"}]}}`))
	require.NoError(t, err)
	require.Equal(t, 30, info.DurationSeconds)
	require.Equal(t, "720p", info.Resolution)
	require.Equal(t, []string{"https://example.com/ref.png"}, info.InputImageURLs)
}

func TestOpenAIVideoRejectsAmbiguousModerationJSON(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields string
	}{
		{"duplicate_prompt", `"prompt":"waves","prompt":"other"`},
		{"case_prompt", `"prompt":"waves","Prompt":"other"`},
		{"alias_only_prompt", `"PROMPT":"other"`},
		{"escaped_prompt", `"prompt":"waves","pro\u006dpt":"other"`},
		{"unicode_case_seconds", `"ſeconds":30`},
		{"unicode_case_mask", `"maſk":"https://example.com/other.png"`},
		{"duplicate_image", `"image":"a","image":"b"`},
		{"case_image", `"Image":"b"`},
		{"duplicate_images", `"images":["a"],"images":["b"]`},
		{"case_images", `"Images":["b"]`},
		{"duplicate_reference_images", `"reference_images":["a"],"reference_images":["b"]`},
		{"case_reference_images", `"Reference_Images":["b"]`},
		{"duplicate_mask", `"mask":"a","mask":"b"`},
		{"case_mask", `"Mask":"b"`},
		{"duplicate_input_reference", `"input_reference":{"image_url":"a"},"input_reference":{"image_url":"b"}`},
		{"case_input_reference", `"Input_Reference":{"image_url":"b"}`},
		{"duplicate_metadata", `"metadata":{"content":[]},"metadata":{"content":[{"image_url":"b"}]}`},
		{"case_metadata", `"Metadata":{"content":[{"image_url":"b"}]}`},
		{"image_duplicate_url", `"image":{"url":"a","url":"b"}`},
		{"image_case_url", `"image":{"URL":"b"}`},
		{"images_duplicate_image_url", `"images":[{"image_url":"a","image_url":"b"}]`},
		{"images_case_image_url", `"images":[{"Image_URL":"b"}]`},
		{"reference_images_nested_duplicate_url", `"reference_images":[{"image_url":{"url":"a","url":"b"}}]`},
		{"mask_nested_case_url", `"mask":{"image_url":{"URL":"b"}}`},
		{"input_reference_duplicate_image_url", `"input_reference":{"image_url":"a","image_url":"b"}`},
		{"input_reference_case_image_url", `"input_reference":{"Image_URL":"b"}`},
		{"input_reference_nested_duplicate_url", `"input_reference":{"image_url":{"url":"a","url":"b"}}`},
		{"metadata_duplicate_content", `"metadata":{"content":[],"content":[{"image_url":"b"}]}`},
		{"metadata_case_content", `"metadata":{"Content":[{"image_url":"b"}]}`},
		{"metadata_duplicate_image_url", `"metadata":{"content":[{"image_url":"a","image_url":"b"}]}`},
		{"metadata_case_image_url", `"metadata":{"content":[{"Image_URL":"b"}]}`},
		{"metadata_nested_duplicate_url", `"metadata":{"content":[{"image_url":{"url":"a","url":"b"}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"example","seconds":5,` + tc.fields + `}`
			_, err := ParseOpenAIVideoRequest("application/json", []byte(body))
			require.Error(t, err)
		})
	}
}

func TestOpenAIVideoModerationJSONPreservesMultipleImages(t *testing.T) {
	body := []byte(`{
		"model":"example","seconds":5,"prompt":"waves",
		"image":[{"url":"https://example.com/a.png"},{"image_url":{"url":"https://example.com/b.png"}}],
		"images":[{"image_url":"https://example.com/c.png"},{"url":"https://example.com/c.png"}],
		"reference_images":["https://example.com/d.png"],
		"mask":{"image_url":{"url":"https://example.com/mask.png"}},
		"input_reference":{"image_url":{"url":"https://example.com/e.png"}},
		"metadata":{"content":[{"image_url":"https://example.com/f.png"},{"image_url":{"url":"https://example.com/g.png"}}],
			"passthrough":1,"passthrough":2,"opaque":{"url":"a","url":"b"}}
	}`)
	info, err := ParseOpenAIVideoRequest("application/json", body)
	require.NoError(t, err)
	require.Equal(t, "waves", info.Prompt)
	require.Equal(t, []string{
		"https://example.com/a.png", "https://example.com/b.png",
		"https://example.com/c.png", "https://example.com/c.png",
		"https://example.com/d.png", "https://example.com/e.png",
		"https://example.com/f.png", "https://example.com/g.png",
	}, info.InputImageURLs)
	require.JSONEq(t, `{"prompt":"waves","images":[
		{"image_url":"https://example.com/a.png"},{"image_url":"https://example.com/b.png"},
		{"image_url":"https://example.com/c.png"},{"image_url":"https://example.com/c.png"},
		{"image_url":"https://example.com/d.png"},{"image_url":"https://example.com/e.png"},
		{"image_url":"https://example.com/f.png"},{"image_url":"https://example.com/g.png"},
		{"image_url":"https://example.com/mask.png"}]}`, string(info.ModerationBody()))
}

type openAIVideoTestPart struct {
	name     string
	value    string
	fileName string
}

func openAIVideoTestMultipart(t *testing.T, parts []openAIVideoTestPart) (string, []byte) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("model", "example"))
	require.NoError(t, writer.WriteField("seconds", "5"))
	for _, part := range parts {
		if part.fileName == "" {
			require.NoError(t, writer.WriteField(part.name, part.value))
			continue
		}
		disposition := mime.FormatMediaType("form-data", map[string]string{"name": part.name, "filename": part.fileName})
		if strings.IndexFunc(part.name, func(r rune) bool { return r > 0x7f }) >= 0 {
			// FormatMediaType encodes non-ASCII names as name*, which FormName
			// does not accept in Go 1.27.5. Preserve the hostile raw
			// field name so this fixture reaches the multipart parser unchanged.
			disposition = fmt.Sprintf(`form-data; name="%s"; filename="%s"`, part.name, part.fileName)
		}
		file, err := writer.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {disposition},
			"Content-Type":        {"image/png"},
		})
		require.NoError(t, err)
		_, err = file.Write([]byte(part.value))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return writer.FormDataContentType(), body.Bytes()
}

func TestOpenAIVideoRejectsAmbiguousModerationMultipart(t *testing.T) {
	for _, tc := range []struct {
		name  string
		parts []openAIVideoTestPart
	}{
		{"duplicate_prompt", []openAIVideoTestPart{{"prompt", "waves", ""}, {"prompt", "other", ""}}},
		{"case_prompt", []openAIVideoTestPart{{"prompt", "waves", ""}, {"Prompt", "other", ""}}},
		{"alias_only_prompt", []openAIVideoTestPart{{"PROMPT", "other", ""}}},
		{"prompt_file", []openAIVideoTestPart{{"prompt", "other", "prompt.txt"}}},
		{"duplicate_seconds", []openAIVideoTestPart{{"seconds", "30", ""}}},
		{"seconds_file", []openAIVideoTestPart{{"seconds", "30", "seconds.txt"}}},
		{"unicode_case_mask", []openAIVideoTestPart{{"maſk", "other", "mask.png"}}},
		{"case_image_file", []openAIVideoTestPart{{"Image", "other", "image.png"}}},
		{"case_indexed_image_file", []openAIVideoTestPart{{"Image[0]", "other", "image.png"}}},
		{"indexed_image_text", []openAIVideoTestPart{{"image[]", "https://example.com/a.png", ""}}},
		{"duplicate_mask_text", []openAIVideoTestPart{{"mask", "a", ""}, {"mask", "b", ""}}},
		{"mixed_mask_aliases", []openAIVideoTestPart{{"mask", "a", ""}, {"mask_image_url", "b", ""}}},
		{"duplicate_mask_files", []openAIVideoTestPart{{"mask", "a", "a.png"}, {"mask", "b", "b.png"}}},
		{"mask_text_then_file", []openAIVideoTestPart{{"mask", "a", ""}, {"mask", "b", "b.png"}}},
		{"mask_file_then_text", []openAIVideoTestPart{{"mask", "a", "a.png"}, {"mask", "b", ""}}},
		{"case_input_reference_file", []openAIVideoTestPart{{"Input_Reference", "other", "image.png"}}},
		{"duplicate_input_reference_text", []openAIVideoTestPart{{"input_reference", `{"image_url":"a"}`, ""}, {"input_reference", `{"image_url":"b"}`, ""}}},
		{"input_reference_duplicate_image_url", []openAIVideoTestPart{{"input_reference", `{"image_url":"a","image_url":"b"}`, ""}}},
		{"input_reference_case_url", []openAIVideoTestPart{{"input_reference", `{"image_url":{"URL":"b"}}`, ""}}},
		{"invalid_input_reference_json", []openAIVideoTestPart{{"input_reference", `{`, ""}}},
		{"duplicate_metadata", []openAIVideoTestPart{{"metadata", `{"content":[]}`, ""}, {"metadata", `{"content":[{"image_url":"b"}]}`, ""}}},
		{"case_metadata", []openAIVideoTestPart{{"Metadata", `{"content":[]}`, ""}}},
		{"metadata_file", []openAIVideoTestPart{{"metadata", `{"content":[]}`, "metadata.json"}}},
		{"metadata_duplicate_content", []openAIVideoTestPart{{"metadata", `{"content":[],"content":[{"image_url":"b"}]}`, ""}}},
		{"metadata_case_image_url", []openAIVideoTestPart{{"metadata", `{"content":[{"Image_URL":"b"}]}`, ""}}},
		{"metadata_nested_duplicate_url", []openAIVideoTestPart{{"metadata", `{"content":[{"image_url":{"url":"a","url":"b"}}]}`, ""}}},
		{"invalid_metadata_json", []openAIVideoTestPart{{"metadata", `{`, ""}}},
		{"unparsed_images_text", []openAIVideoTestPart{{"images", `[{"url":"b"}]`, ""}}},
		{"unparsed_reference_images_text", []openAIVideoTestPart{{"reference_images", `["b"]`, ""}}},
		{"unparsed_reference_images_file", []openAIVideoTestPart{{"reference_images", "b", "image.png"}}},
		{"unparsed_first_frame_text", []openAIVideoTestPart{{"first_frame", "b", ""}}},
		{"unparsed_last_frame_text", []openAIVideoTestPart{{"last_frame", "b", ""}}},
		{"unparsed_image_url_file", []openAIVideoTestPart{{"image_url", "b", "image.png"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			contentType, body := openAIVideoTestMultipart(t, tc.parts)
			_, err := ParseOpenAIVideoRequest(contentType, body)
			require.Error(t, err)
		})
	}
}

func TestOpenAIVideoModerationMultipartPreservesMultipleImages(t *testing.T) {
	contentType, body := openAIVideoTestMultipart(t, []openAIVideoTestPart{
		{"prompt", "waves", ""},
		{"image", "https://example.com/a.png", ""},
		{"image", "https://example.com/b.png", ""},
		{"image_url", "https://example.com/c.png", ""},
		{"image_url", "https://example.com/c.png", ""},
		{"image", "a", "a.png"},
		{"image", "b", "b.png"},
		{"image[]", "c", "c.png"},
		{"image[0]", "d", "d.png"},
		{"images", "e", "e.png"},
		{"images", "f", "f.png"},
		{"input_reference", "g", "g.png"},
		{"input_reference", "h", "h.png"},
		{"first_frame", "i", "i.png"},
		{"last_frame", "j", "j.png"},
		{"mask", "mask", "mask.png"},
		{"metadata", `{"content":[{"image_url":"https://example.com/d.png"},{"image_url":{"url":"https://example.com/e.png"}}],"passthrough":1,"passthrough":2}`, ""},
	})
	info, err := ParseOpenAIVideoRequest(contentType, body)
	require.NoError(t, err)
	require.Equal(t, "waves", info.Prompt)
	require.Equal(t, []string{
		"https://example.com/a.png", "https://example.com/b.png",
		"https://example.com/c.png", "https://example.com/c.png",
		"https://example.com/d.png", "https://example.com/e.png",
	}, info.InputImageURLs)
	require.Len(t, info.Uploads, 10)
	for i, upload := range info.Uploads {
		require.Equal(t, []byte{byte('a' + i)}, upload.Data)
	}
	require.NotNil(t, info.MaskUpload)
	require.Equal(t, []byte("mask"), info.MaskUpload.Data)
	moderation := info.ModerationBody()
	require.Equal(t, int64(17), gjson.GetBytes(moderation, "images.#").Int())
	require.Contains(t, string(moderation), "data:image/png;base64,YQ==")
	require.Contains(t, string(moderation), "data:image/png;base64,ag==")
	require.Contains(t, string(moderation), "data:image/png;base64,bWFzaw==")
	contentType, body = openAIVideoTestMultipart(t, []openAIVideoTestPart{
		{"input_reference", `{"image_url":{"url":"https://example.com/ref.png"}}`, ""},
		{"mask_image_url", "https://example.com/mask.png", ""},
	})
	info, err = ParseOpenAIVideoRequest(contentType, body)
	require.NoError(t, err)
	require.Equal(t, []string{"https://example.com/ref.png"}, info.InputImageURLs)
	require.Equal(t, "https://example.com/mask.png", info.MaskImageURL)
}

func TestOpenAIVideoAccountOptIn(t *testing.T) {
	account := seedanceTestAccount()
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos))
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilitySeedance))
	account.Credentials["openai_capabilities"] = []string{"seedance", "videos"}
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos))
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilitySeedance))
	account.Type = AccountTypeOAuth
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos))
}

func TestOpenAIVideoChannelPrice(t *testing.T) {
	for _, tc := range []struct {
		mode BillingMode
		want float64
	}{
		{BillingModeVideo, 12},
		{BillingModePerRequest, 0.4},
	} {
		t.Run(string(tc.mode), func(t *testing.T) {
			groupID := int64(32)
			price := 0.4
			svc := newOpenAIRecordUsageServiceForTest(nil, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
			cache := newEmptyChannelCache()
			cache.channelByGroupID[groupID] = &Channel{ID: groupID, Status: StatusActive}
			cache.pricingByGroupModel[channelModelKey{groupID: groupID, model: "video-model"}] = &ChannelModelPricing{
				BillingMode: tc.mode, PerRequestPrice: &price,
			}
			cache.loadedAt = time.Now()
			channels := &ChannelService{}
			channels.cache.Store(cache)
			svc.resolver = NewModelPricingResolver(channels, svc.billingService)
			key := &APIKey{GroupID: &groupID, Group: &Group{ID: groupID, Platform: PlatformOpenAI}}
			result := &OpenAIForwardResult{ResponseID: openAIVideoTaskPrefix + "2014b840-5350-4000-8000-100f38f89d5c",
				VideoCount: 1, VideoDurationSeconds: 30, VideoResolution: "720p"}
			require.InDelta(t, tc.want, svc.calculateOpenAIVideoCost(context.Background(), "video-model", key, result, 1).ActualCost, 1e-9)
		})
	}
}

func TestSeedanceVideoResolutionPricingInputs(t *testing.T) {
	for _, tc := range []struct {
		body string
		want string
	}{
		{`{"model":"seedance-2.5","seconds":5}`, "720p"},
		{`{"model":"seedance-2.5","seconds":5,"resolution":"4K"}`, "4k"},
		{`{"model":"seedance-2.5","seconds":5,"size":"3840x2160"}`, "4k"},
		{`{"model":"seedance-2.5","seconds":5,"size":"2160x3840"}`, "4k"},
		{`{"model":"seedance-2.5-480p","seconds":5}`, "480p"},
		{`{"model":"seedance-2.5-720p","seconds":5,"resolution":"480p"}`, "480p"},
		{`{"model":"seedance-2.5-4k","seconds":5}`, "4k"},
		{`{"model":"seedance-2.5","seconds":5,"resolution":"720p","size":"1280x720"}`, "720p"},
		{`{"model":"other-video","seconds":5}`, "480p"},
	} {
		info, err := ParseOpenAIVideoRequest("application/json", []byte(tc.body))
		require.NoError(t, err, tc.body)
		require.Equal(t, tc.want, info.Resolution, tc.body)
	}
	for _, body := range []string{
		`{"model":"seedance-2.5","seconds":5,"resolution":"unknown"}`,
		`{"model":"seedance-2.5","seconds":5,"resolution":"480p","size":"1280x720"}`,
		`{"model":"seedance-2.5","seconds":5,"size":"768x1024"}`,
	} {
		_, err := ParseOpenAIVideoRequest("application/json", []byte(body))
		require.Error(t, err, body)
	}
}

func TestOpenAIVideo4KTierAndPerRequestUnits(t *testing.T) {
	for _, tc := range []struct {
		mode BillingMode
		want float64
	}{{BillingModeVideo, 30.15}, {BillingModePerRequest, 6.03}} {
		t.Run(string(tc.mode), func(t *testing.T) {
			groupID := int64(32)
			fallback, fourK := 1.51, 6.03
			svc := newOpenAIRecordUsageServiceForTest(nil, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
			cache := newEmptyChannelCache()
			cache.channelByGroupID[groupID] = &Channel{ID: groupID, Status: StatusActive}
			cache.pricingByGroupModel[channelModelKey{groupID: groupID, model: "seedance-2.5"}] = &ChannelModelPricing{
				BillingMode: tc.mode, PerRequestPrice: &fallback,
				Intervals: []PricingInterval{{TierLabel: "4k", PerRequestPrice: &fourK}},
			}
			cache.loadedAt = time.Now()
			channels := &ChannelService{}
			channels.cache.Store(cache)
			svc.resolver = NewModelPricingResolver(channels, svc.billingService)
			key := &APIKey{GroupID: &groupID, Group: &Group{ID: groupID, Platform: PlatformOpenAI}}
			result := &OpenAIForwardResult{ResponseID: openAIVideoTaskPrefix + "2014b840-5350-4000-8000-100f38f89d5c",
				VideoCount: 1, VideoDurationSeconds: 5, VideoResolution: "4k"}
			require.InDelta(t, tc.want, svc.calculateOpenAIVideoCost(context.Background(), "seedance-2.5", key, result, 1).ActualCost, 1e-9)
			result.ResponseID = "legacy-xai-task"
			require.Equal(t, VideoBillingResolution480P, result.VideoBillingResolution())
		})
	}
}

func newOpenAIVideoTierPricingServiceForTest(model string, mode BillingMode, tiers []PricingInterval) (*OpenAIGatewayService, *APIKey) {
	groupID := int64(32)
	fallback := 1.51
	svc := newOpenAIRecordUsageServiceForTest(nil, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
	cache := newEmptyChannelCache()
	cache.channelByGroupID[groupID] = &Channel{ID: groupID, Status: StatusActive}
	cache.pricingByGroupModel[channelModelKey{groupID: groupID, model: model}] = &ChannelModelPricing{
		BillingMode: mode, PerRequestPrice: &fallback, Intervals: tiers,
	}
	cache.loadedAt = time.Now()
	channels := &ChannelService{}
	channels.cache.Store(cache)
	svc.channelService = channels
	svc.resolver = NewModelPricingResolver(channels, svc.billingService)
	return svc, &APIKey{GroupID: &groupID, Group: &Group{ID: groupID, Platform: PlatformOpenAI}}
}

type openAIVideoPricingRefreshRepo struct {
	GroupRepository
	group *Group
	calls int
}

func (r *openAIVideoPricingRefreshRepo) GetByIDLite(context.Context, int64) (*Group, error) {
	r.calls++
	return r.group, nil
}

func TestOpenAIVideo4KChannelPriceOverridesLegacyGroupPrice(t *testing.T) {
	for _, tc := range []struct {
		mode       BillingMode
		wantTotal  float64
		wantActual float64
	}{
		{BillingModeVideo, 361.8, 452.25},
		{BillingModePerRequest, 12.06, 15.075},
		{BillingModeImage, 12.06, 15.075},
	} {
		for _, source := range []string{"flat", "per_model", "fresh_flat", "fresh_per_model"} {
			t.Run(string(tc.mode)+"/"+source, func(t *testing.T) {
				legacy, fourK := 0.11, 6.03
				svc, key := newOpenAIVideoTierPricingServiceForTest("seedance-2.5", tc.mode,
					[]PricingInterval{{TierLabel: "4k", PerRequestPrice: &fourK}})
				group := &Group{ID: *key.GroupID, Platform: PlatformOpenAI, VideoPrice480P: &legacy}
				if source == "per_model" || source == "fresh_per_model" {
					group.VideoModelPrices = map[string]map[string]float64{"seedance-2.5": {"480p": 0.44}}
				}
				repo := &openAIVideoPricingRefreshRepo{group: group}
				svc.channelService.groupRepo = repo
				fresh := source == "fresh_flat" || source == "fresh_per_model"
				if !fresh {
					key.Group = group
				}
				originalGroup := key.Group
				result := &OpenAIForwardResult{
					ResponseID: openAIVideoTaskPrefix + "2014b840-5350-4000-8000-100f38f89d5c",
					VideoCount: 2, VideoDurationSeconds: 30, VideoResolution: "4k",
				}

				cost := svc.calculateOpenAIVideoCost(context.Background(), "seedance-2.5", key, result, 1.25)

				require.InDelta(t, tc.wantTotal, cost.TotalCost, 1e-9)
				require.InDelta(t, tc.wantActual, cost.ActualCost, 1e-9)
				require.Equal(t, string(BillingModeVideo), cost.BillingMode)
				require.Equal(t, "4k", result.VideoBillingResolution())
				require.Equal(t, 30, result.VideoBillingDuration())
				require.Equal(t, 2, result.VideoCount)
				require.Same(t, originalGroup, key.Group)
				if fresh {
					require.Equal(t, 1, repo.calls)
				} else {
					require.Zero(t, repo.calls)
				}
			})
		}
	}
}

func TestOpenAIVideoLegacyGroupPricePriority(t *testing.T) {
	for _, source := range []string{"flat", "per_model", "native_xai"} {
		for _, tc := range []struct {
			resolution string
			flatPrice  float64
			modelPrice float64
		}{
			{"480p", 0.11, 0.44},
			{"720p", 0.22, 0.55},
			{"1080p", 0.33, 0.66},
		} {
			t.Run(source+"/"+tc.resolution, func(t *testing.T) {
				model, fourK := "seedance-2.5", 6.03
				if source == "native_xai" {
					model = "grok-imagine-video"
				}
				svc, key := newOpenAIVideoTierPricingServiceForTest(model, BillingModeVideo,
					[]PricingInterval{{TierLabel: "4k", PerRequestPrice: &fourK}})
				p480, p720, p1080 := 0.11, 0.22, 0.33
				key.Group.VideoPrice480P, key.Group.VideoPrice720P, key.Group.VideoPrice1080P = &p480, &p720, &p1080
				price, duration := tc.flatPrice, 30
				if source == "per_model" {
					key.Group.VideoModelPrices = map[string]map[string]float64{model: {tc.resolution: tc.modelPrice}}
					price = tc.modelPrice
				}
				result := &OpenAIForwardResult{
					ResponseID: openAIVideoTaskPrefix + "2014b840-5350-4000-8000-100f38f89d5c",
					VideoCount: 2, VideoDurationSeconds: 30, VideoResolution: tc.resolution,
				}
				if source == "native_xai" {
					result.ResponseID, duration = "legacy-xai-task", 15
				}

				cost := svc.calculateOpenAIVideoCost(context.Background(), model, key, result, 1.25)

				require.InDelta(t, price*2*float64(duration), cost.TotalCost, 1e-9)
				require.InDelta(t, price*2*float64(duration)*1.25, cost.ActualCost, 1e-9)
				require.Equal(t, duration, result.VideoBillingDuration())
				require.Equal(t, tc.resolution, result.VideoBillingResolution())
			})
		}
	}
}

func TestOpenAIVideo4KPricingBoundaries(t *testing.T) {
	for _, name := range []string{"group_4k_override", "fresh_group_4k_override", "no_channel_4k", "native_xai_4k"} {
		t.Run(name, func(t *testing.T) {
			legacy, fourK, groupFourK := 0.11, 6.03, 2.5
			tiers := []PricingInterval{{TierLabel: "4k", PerRequestPrice: &fourK}}
			if name == "no_channel_4k" {
				tiers = nil
			}
			model := "seedance-2.5"
			if name == "native_xai_4k" {
				model = "grok-imagine-video"
			}
			svc, key := newOpenAIVideoTierPricingServiceForTest(model, BillingModeVideo, tiers)
			key.Group.VideoPrice480P = &legacy
			result := &OpenAIForwardResult{
				ResponseID: openAIVideoTaskPrefix + "2014b840-5350-4000-8000-100f38f89d5c",
				VideoCount: 2, VideoDurationSeconds: 30, VideoResolution: "4k",
			}
			wantTotal, wantActual := 6.6, 8.25
			var repo *openAIVideoPricingRefreshRepo
			if name == "group_4k_override" || name == "fresh_group_4k_override" {
				key.Group.ModelPricing = []ChannelModelPricing{{
					Platform: PlatformOpenAI, Models: []string{"seedance-2.5"}, BillingMode: BillingModeVideo,
					Intervals: []PricingInterval{{TierLabel: "4k", PerRequestPrice: &groupFourK}},
				}}
				wantTotal, wantActual = 150, 187.5
				if name == "fresh_group_4k_override" {
					repo = &openAIVideoPricingRefreshRepo{group: key.Group}
					svc.channelService.groupRepo = repo
					key.Group = &Group{ID: *key.GroupID, Platform: PlatformOpenAI}
				}
			} else if name == "native_xai_4k" {
				result.ResponseID = "legacy-xai-task"
				wantTotal, wantActual = 3.3, 4.125
			}
			originalGroup := key.Group

			cost := svc.calculateOpenAIVideoCost(context.Background(), model, key, result, 1.25)

			require.InDelta(t, wantTotal, cost.TotalCost, 1e-9)
			require.InDelta(t, wantActual, cost.ActualCost, 1e-9)
			require.Same(t, originalGroup, key.Group)
			if repo != nil {
				require.Equal(t, 1, repo.calls)
				require.Empty(t, key.Group.ModelPricing)
				require.Nil(t, key.Group.VideoPrice480P)
			}
		})
	}
}

func TestOpenAIRecordUsageCostFreshGroup4KOverride(t *testing.T) {
	legacy, fourK, groupFourK := 0.11, 6.03, 2.5
	svc, key := newOpenAIVideoTierPricingServiceForTest("seedance-2.5", BillingModeVideo,
		[]PricingInterval{{TierLabel: "4k", PerRequestPrice: &fourK}})
	originalGroup := key.Group
	repo := &openAIVideoPricingRefreshRepo{group: &Group{
		ID: *key.GroupID, Platform: PlatformOpenAI, VideoPrice480P: &legacy,
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{"seedance-2.5"}, BillingMode: BillingModeVideo,
			Intervals: []PricingInterval{{TierLabel: "4k", PerRequestPrice: &groupFourK}},
		}},
	}}
	svc.channelService.groupRepo = repo
	result := &OpenAIForwardResult{
		ResponseID: openAIVideoTaskPrefix + "2014b840-5350-4000-8000-100f38f89d5c",
		VideoCount: 2, VideoDurationSeconds: 30, VideoResolution: "4k",
	}

	cost, err := svc.calculateOpenAIRecordUsageCost(context.Background(), result, key, []string{"seedance-2.5"},
		9, 7, 1.25, 5, UsageTokens{}, "", nil, false, time.Time{})

	require.NoError(t, err)
	require.InDelta(t, 150, cost.TotalCost, 1e-9)
	require.InDelta(t, 187.5, cost.ActualCost, 1e-9)
	require.Equal(t, string(BillingModeVideo), cost.BillingMode)
	require.Equal(t, 1, repo.calls)
	require.Same(t, originalGroup, key.Group)
	require.Empty(t, key.Group.ModelPricing)
}

type openAIVideoPendingCapture struct {
	GatewayCache
	body []byte
}

func (c *openAIVideoPendingCapture) SetGrokVideoPendingBilling(_ context.Context, _ string, body []byte, _ time.Duration) error {
	c.body = append([]byte(nil), body...)
	return nil
}

func TestOpenAIVideoPendingPreserves4K(t *testing.T) {
	cache := &openAIVideoPendingCapture{}
	svc := &OpenAIGatewayService{cache: cache}
	err := svc.StoreGrokVideoPendingBilling(context.Background(), openAIVideoTaskPrefix+"2014b840-5350-4000-8000-100f38f89d5c", 1, 2,
		GrokVideoPendingBilling{Model: "seedance-2.5", VideoResolution: "4k", VideoDurationSeconds: 30})
	require.NoError(t, err)
	require.Equal(t, "4k", gjson.GetBytes(cache.body, "video_resolution").String())
	require.Equal(t, int64(30), gjson.GetBytes(cache.body, "video_duration_seconds").Int())
}
