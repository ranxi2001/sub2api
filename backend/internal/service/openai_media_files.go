package service

import (
	"context"
	"net/url"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/tidwall/gjson"
)

const OpenAIEndpointCapabilityFiles OpenAIEndpointCapability = "openai_files"

// Share the Files implementation, not the provider's ownership or quota keys.
type openAIFileScope struct{}
type openAIFileProbe struct{}

func WithOpenAIFileProbe(ctx context.Context) context.Context {
	return context.WithValue(ctx, openAIFileProbe{}, true)
}
func WithOpenAIFileScope(ctx context.Context) context.Context {
	return context.WithValue(ctx, openAIFileScope{}, true)
}
func IsOpenAIFileScope(ctx context.Context) bool {
	enabled, _ := ctx.Value(openAIFileScope{}).(bool)
	return enabled
}

func (a *Account) supportsOpenAIFiles() bool {
	return a != nil && a.IsOpenAIApiKey() && !a.HasManagedOpenAIConnections() && !a.UsesOpenAICodexProtocol() &&
		!a.routesByModel() && !a.IsAdaptiveAPIProtocol() && !isDeepseekOfficialHost(a.GetOpenAIBaseURL()) &&
		a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityResponses)
}

// Use the same type list for the negative probe and the decoded block check.
var openAIMediaFileTypes = []string{"input_audio", "input_video_reference", "video_read_call", "video_metadata_call"}

// Unlike input_file/image, these new Responses parts can only reference
// uploads made by this user via Files. Inspect message, tool and replay items.
func openAIMediaFileIDs(body []byte) []string {
	if !deepseekMayHaveFileID(body, openAIMediaFileTypes...) {
		return nil
	}
	var ids []string
	visit := func(part gjson.Result) {
		if deepseekFileBlockType(part, openAIMediaFileTypes...) {
			eachFileField(part, "file_id", func(id gjson.Result) {
				if id.Type != gjson.Null {
					ids = append(ids, id.Str)
				}
			})
		}
	}
	eachFileField(parseRawJSONView(body), "input", func(input gjson.Result) {
		eachFilePart(input, func(item gjson.Result) {
			visit(item)
			for _, key := range []string{"content", "output"} {
				eachFileField(item, key, func(parts gjson.Result) {
					if parts.IsObject() {
						visit(parts)
					} else {
						eachFilePart(parts, visit)
					}
				})
			}
		})
	})
	return ids
}

func (s *OpenAIGatewayService) BindOpenAIMediaFiles(ctx context.Context, userID int64, body []byte) (context.Context, error) {
	if isStagedOpenAIVideoRequest(ctx, body) {
		return ctx, nil
	}
	ids := openAIMediaFileIDs(body)
	if len(ids) == 0 {
		return ctx, nil
	}
	owner, err := lookupDeepseekFileBinding(WithOpenAIFileScope(ctx), s.cache, userID, ids)
	if err != nil {
		return ctx, deepseekReferenceError(err)
	}
	return withDeepseekFileAccount(ctx, owner.accountID), nil
}

func (s *OpenAIGatewayService) CheckOpenAIMediaFiles(ctx context.Context, key *APIKey, account *Account, body []byte) error {
	if isStagedOpenAIVideoRequest(ctx, body) {
		return nil
	}
	ids := openAIMediaFileIDs(body)
	if len(ids) == 0 {
		return nil
	}
	if key == nil || !account.supportsOpenAIFiles() {
		return invalidFileRequest("Media files require their original Responses account")
	}
	owner, err := lookupDeepseekFileBinding(WithOpenAIFileScope(ctx), s.cache, key.UserID, ids)
	if err != nil {
		return deepseekReferenceError(err)
	}
	target, err := url.Parse(buildOpenAIResponsesURL(strings.TrimSpace(account.GetOpenAIBaseURL())))
	if err != nil || account.ID != owner.accountID || deepseekStorageOrigin(target) != owner.origin {
		return invalidFileRequest("Referenced media file belongs to a different upstream")
	}
	return nil
}

func isStagedOpenAIVideoRequest(ctx context.Context, body []byte) bool {
	if openaivideo.File(ctx) == nil {
		return false
	}
	fileID, matched, err := openaivideo.Reference(body)
	return matched && err == nil && fileID == openaivideo.FileID(ctx)
}
