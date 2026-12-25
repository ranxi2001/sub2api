package openaivideo

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
)

func TestBridgeFileIDNamespace(t *testing.T) {
	id, err := newFileID()
	if err != nil || !strings.HasPrefix(id, "file-cvx-") || !IsBridgeFileID(id) {
		t.Fatalf("new bridge ID: %v", err)
	}
	for _, other := range []string{"file-control", "file_abc", "file-" + strings.Repeat("a", 32), id[1:], id + "a", id[:len(id)-1] + "G"} {
		if IsBridgeFileID(other) {
			t.Fatalf("accepted non-bridge ID %q", other)
		}
	}
}

func pcmTestClip(samples int) []byte {
	wav := make([]byte, 44+samples*2)
	le := binary.LittleEndian
	copy(wav, "RIFF")
	le.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	le.PutUint32(wav[16:], 16)
	le.PutUint16(wav[20:], 1)
	le.PutUint16(wav[22:], 1)
	le.PutUint32(wav[24:], 24000)
	le.PutUint32(wav[28:], 48000)
	le.PutUint16(wav[32:], 2)
	le.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	le.PutUint32(wav[40:], uint32(samples*2))
	for i := range samples {
		le.PutUint16(wav[44+2*i:], uint16(i%1000))
	}
	return wav
}

func testAudioBlock(mime, data string) string {
	return fmt.Sprintf(`{"type":"audio","mimeType":%q,"data":%q}`, mime, data)
}

func audioMCPTransport(t *testing.T, blocks string) *fakeTransport {
	t.Helper()
	return audioMCPResultTransport(t, `{"content":[`+blocks+`]}`)
}

func audioMCPResultTransport(t *testing.T, result string) *fakeTransport {
	t.Helper()
	mcp := mcpHandler(t, func() *http.Response {
		return response(http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":`+result+`}`)
	})
	return &fakeTransport{handle: func(r recordedRequest, n int) *http.Response {
		switch r.URL {
		case filesURL:
			return response(http.StatusOK, "application/json", `{"file_id":"file_abc","upload_url":"`+signedUploadURL+`"}`)
		case signedUploadURL:
			return response(http.StatusCreated, "", "")
		case filesURL + "/file_abc/uploaded":
			return response(http.StatusOK, "application/json", `{"status":"success","download_url":"https://example.invalid/video"}`)
		default:
			return mcp(r, n)
		}
	}}
}

func TestAudioOptInRemoteReplay(t *testing.T) {
	wav := base64.StdEncoding.EncodeToString(pcmTestClip(12000))
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("audio-%t", enabled), func(t *testing.T) {
			tr := audioMCPTransport(t, testAudioBlock("audio/wav", wav)+","+imageBlocks(2))
			store := NewStore()
			lease := store.NewWorkingLease()
			defer lease.ReleaseAll()
			ctx := WithWorkingLease(WithFile(t.Context(), "file-control", []byte("control")), lease)
			ctx = WithAudio(WithAudio(ctx, true), enabled)
			moderated := 0
			ctx = WithFrameModerator(ctx, func(_ context.Context, frames []string) error {
				moderated++
				if len(frames) != 2 || !strings.HasPrefix(frames[0], "data:image/jpeg;") || !strings.HasPrefix(frames[1], "data:image/jpeg;") {
					t.Fatal("moderator must receive every image and no audio")
				}
				return nil
			})
			turns := 0
			out, err := runVideoFixture(ctx, []byte(requestBody), newRemote(tr), func(body []byte) ([]byte, error) {
				turns++
				doc := ojson.ParseBytes(body)
				if strings.Contains(doc.Get("tools.0.description").String(), "frames only") == enabled {
					t.Fatal("wrong reader description")
				}
				if turns == 1 {
					return []byte(callBody), nil
				}
				if moderated != turns-1 {
					t.Fatal("media sent before moderation")
				}
				for n := 1; n < turns; n++ {
					msg := doc.Get(fmt.Sprintf("input.%d", 3*n))
					if msg.Get("role").String() != "user" || msg.Get("content.0.type").String() != "input_image" ||
						msg.Get("content.1.type").String() != "input_image" {
						t.Fatal("missing replayed frames")
					}
					if enabled {
						if msg.Get("content.2.type").String() != "input_audio" || msg.Get("content.2.audio_url").String() != audioURLPrefix+wav ||
							msg.Get("content.2.format").Exists() {
							t.Fatal("audio was absent or altered")
						}
					} else if msg.Get("content.2").Exists() {
						t.Fatal("unexpected audio in frames-only mode")
					}
				}
				if turns == 2 {
					next := strings.NewReplacer("call_1", "call_2", `"start\":0`, `"start\":6`, `"end\":6`, `"end\":12`).Replace(callBody)
					return []byte(next), nil
				}
				return []byte(answerBody), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if turns != 3 || moderated != 2 || bytes.Contains(out, []byte("base64")) {
				t.Fatal("unexpected output or turn count")
			}
			wanted := `["frames"]`
			if enabled {
				wanted = `["frames","audio"]`
			}
			seen := 0
			for _, req := range tr.all() {
				if ojson.Get(req.Body, "method").String() == "tools/call" {
					args := ojson.Get(req.Body, "params.arguments")
					if args.Get("modalities").Raw != wanted || args.Get("start").Int() != int64(seen*6) || args.Get("end").Int() != int64((seen+1)*6) {
						t.Fatal("wrong MCP request")
					}
					seen++
				}
			}
			doc := ojson.ParseBytes(out)
			if seen != 2 || doc.Get("output.1.modalities").Raw != wanted || doc.Get("output.1.audio").Exists() != enabled || doc.Get("usage.total_tokens").Int() != 131 {
				t.Fatal("wrong synthesized read or billing")
			}
			if enabled && (doc.Get("output.1.audio.start_seconds").Float() != 6 || doc.Get("output.1.audio.end_seconds").Float() != 6.5) {
				t.Fatal("actual soundtrack interval was not reported")
			}
			if enabled && store.WorkingUsed() < int64(2*len(wav)) {
				t.Fatal("audio not charged to working lease")
			}
			lease.ReleaseAll()
			if store.WorkingUsed() != 0 {
				t.Fatal("working lease did not drain")
			}
		})
	}
}

func TestAudioRejectsAbsentInvalidAndOversize(t *testing.T) {
	wav := base64.StdEncoding.EncodeToString(pcmTestClip(2400))
	valid := testAudioBlock("audio/wav", wav)
	silent := pcmTestClip(2400)
	clear(silent[44:])
	for _, tc := range []struct {
		name, extra string
		want        error
	}{
		{"absent", "", ErrAudioUnavailable},
		{"silent", "," + testAudioBlock("audio/wav", base64.StdEncoding.EncodeToString(silent)), ErrAudioSilent},
		{"duplicate", "," + valid + "," + valid, errAudioInvalid},
		{"wrong MIME", "," + testAudioBlock("video/mp4", wav), errAudioInvalid},
		{"corrupt base64", "," + testAudioBlock("audio/wav", "@@=="), errAudioInvalid},
		{"not wave", "," + testAudioBlock("audio/wav", "YWJj"), errAudioInvalid},
		{"remote URL", "," + testAudioBlock("audio/wav", "https://example.invalid/x"), errAudioInvalid},
		{"oversize", "," + testAudioBlock("audio/wav", strings.Repeat("Q", maxAudioClipBytes)), errAudioBudget},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := audioMCPTransport(t, imageBlocks(1)+tc.extra)
			store := NewStore()
			lease := store.NewWorkingLease()
			defer lease.ReleaseAll()
			ctx := WithWorkingLease(WithAudio(t.Context(), true), lease)
			_, err := newRemote(tr).View(ctx, "sediment://file_abc", 0, 1, 1)
			if !errors.Is(err, tc.want) || !IsAccountNeutralError(err) || store.WorkingUsed() != 0 {
				t.Fatalf("wanted a scoped rejection and no retained bytes, got %v, %d", err, store.WorkingUsed())
			}
		})
	}
}

func TestAudioPCMValidation(t *testing.T) {
	t.Run("quiet nonzero sample at end", func(t *testing.T) {
		clip := pcmTestClip(2400)
		clear(clip[44:])
		clip[len(clip)-2] = 1
		if _, err := checkedWAVDuration(base64.StdEncoding.EncodeToString(clip), maxAudioClipBytes, 1); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("streamed WAV", func(t *testing.T) {
		clip := pcmTestClip(2400)
		binary.LittleEndian.PutUint32(clip[4:], 0xffffffff)
		binary.LittleEndian.PutUint32(clip[40:], 0xffffffff)
		if seconds, err := checkedWAVDuration(base64.StdEncoding.EncodeToString(clip), maxAudioClipBytes, 1); err != nil || seconds != 0.1 {
			t.Fatalf("duration %g: %v", seconds, err)
		}
	})
	for name, change := range map[string]func([]byte){
		"bad RIFF":        func(p []byte) { p[0] = 0 },
		"wrong size":      func(p []byte) { p[4]++ },
		"not PCM":         func(p []byte) { p[20] = 3 },
		"missing format":  func(p []byte) { p[12] = 0 },
		"misaligned":      func(p []byte) { p[32] = 3 },
		"invalid rate":    func(p []byte) { p[24] = 0 },
		"truncated chunk": func(p []byte) { p[40]++ },
		"invalid width":   func(p []byte) { p[34] = 8 },
	} {
		t.Run(name, func(t *testing.T) {
			clip := pcmTestClip(2400)
			change(clip)
			if _, err := checkedWAVDuration(base64.StdEncoding.EncodeToString(clip), maxAudioClipBytes, 1); !errors.Is(err, errAudioInvalid) {
				t.Fatalf("bad PCM accepted: %v", err)
			}
		})
	}
	for _, samples := range []int{0, 599, 48000} {
		if _, err := checkedWAVDuration(base64.StdEncoding.EncodeToString(pcmTestClip(samples)), maxAudioClipBytes, 1); !errors.Is(err, errAudioInvalid) {
			t.Fatalf("invalid duration: %v", err)
		}
	}
}

func TestVideoIncompleteResultStopsBeforeReplay(t *testing.T) {
	audio := testAudioBlock("audio/wav", base64.StdEncoding.EncodeToString(pcmTestClip(2400)))
	for _, tc := range []struct {
		name, flags string
	}{
		{"cursor", `"nextCursor":"another"`},
		{"cursor snake case", `"next_cursor":"another"`},
		{"more", `"has_more":true`},
		{"nested metadata", `"_meta":{"pagination":{"hasMore":true}}`},
		{"truncated", `"truncated":true`},
		{"structured content", `"structuredContent":{"audio":{"is_truncated":true}}`},
		{"partial status", `"status":"partial"`},
		{"incomplete", `"complete":false`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Place an explicit partial marker alongside a valid image and PCM
			// block. Neither modality can be sent to the model.
			tr := audioMCPResultTransport(t, `{`+tc.flags+`,"content":[`+imageBlocks(1)+","+audio+`]}`)
			var turns int
			ctx := WithAudio(WithFile(t.Context(), "file-control", []byte("control")), true)
			_, err := runVideoFixture(ctx, []byte(requestBody), newRemote(tr), func([]byte) ([]byte, error) {
				turns++
				return []byte(callBody), nil
			})
			if turns != 1 || !errors.Is(err, ErrVideoIncomplete) || !IsAccountNeutralError(err) {
				t.Fatalf("unexpected replay after %d turns: %v", turns, err)
			}
		})
	}
	partial := `{"content":[` + imageBlocks(1) + `,{"type":"audio","_meta":{"truncated":true}}]}`
	if _, _, err := framesFromResult([]byte(partial), 0, nil); !errors.Is(err, ErrVideoIncomplete) {
		t.Fatalf("partial block was accepted: %v", err)
	}
	complete := `{"has_more":false,"nextCursor":null,"next_cursor":"","truncated":false,"content":[{"type":"text","text":"{\"truncated\":true}"},` + imageBlocks(1) + `]}`
	if _, _, err := framesFromResult([]byte(complete), 0, nil); err != nil {
		t.Fatalf("complete result rejected: %v", err)
	}
}

func TestAudioWindowAndRemainingBudget(t *testing.T) {
	wav := base64.StdEncoding.EncodeToString(pcmTestClip(2400))
	tr := audioMCPTransport(t, imageBlocks(1)+","+testAudioBlock("audio/wav", wav))
	r := newRemote(tr)
	ctx := WithAudio(t.Context(), true)
	for _, end := range []float64{0, maxAudioWindowSeconds + 1} {
		if _, err := r.View(ctx, "sediment://file_abc", 0, end, 0.01); !errors.Is(err, errAudioWindow) {
			t.Fatalf("window %g: %v", end, err)
		}
	}
	if len(tr.all()) != 0 {
		t.Fatal("invalid window reached network")
	}
	exact := len(wav) + len(audioURLPrefix)
	for _, n := range []int{0, exact - 1, exact} {
		scope := context.WithValue(ctx, audioBudgetKey{}, n)
		got, err := r.View(scope, "sediment://file_abc", 0, 1, 1)
		if n < exact && !errors.Is(err, errAudioBudget) {
			t.Fatalf("did not enforce remaining budget %d: %v", n, err)
		}
		if n == exact && (err != nil || len(got) != 2) {
			t.Fatalf("rejected valid budget: %v", err)
		}
	}
}

func TestAudioReplayIntegrity(t *testing.T) {
	wav := base64.StdEncoding.EncodeToString(pcmTestClip(2400))
	for _, field := range []string{"content.1.audio_url", "content.1.file_id", "content.1.type", "role"} {
		t.Run(field, func(t *testing.T) {
			tr := audioMCPTransport(t, imageBlocks(1)+","+testAudioBlock("audio/wav", wav))
			ctx := WithAudio(WithFile(t.Context(), "file-control", []byte("control")), true)
			n := 0
			_, err := Run(ctx, []byte(requestBody), newRemote(tr), func(p []byte, turn *Turn) ([]byte, error) {
				n++
				if n == 1 {
					return []byte(callBody), turn.Prepare(ctx, p)
				}
				doc := ojson.NewDoc(p)
				if err := doc.Set("input.3."+field, "changed"); err != nil {
					t.Fatal(err)
				}
				return []byte(answerBody), turn.Prepare(ctx, doc.Bytes())
			})
			if !errors.As(err, new(TurnError)) || n != 2 {
				t.Fatalf("tampered %s accepted: %v", field, err)
			}
		})
	}
}

func TestAutoAudioTrackSelection(t *testing.T) {
	track := func(kind string) []byte {
		return mp4TestBox("trak", mp4TestBox("mdia", mp4TestBox("hdlr", make([]byte, 8), []byte(kind), make([]byte, 13))))
	}
	for _, tc := range []struct {
		name      string
		extra     []byte
		wantAudio bool
	}{
		{"video only", nil, false},
		{"subtitles", track("subt"), false},
		{"soundtrack", track("soun"), true},
		{"missing media", mp4TestBox("trak"), true},
		{"incomplete handler", mp4TestBox("trak", mp4TestBox("mdia", mp4TestBox("hdlr"))), true},
		{"unknown handler", track("????"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := NewStore()
			defer store.Stop()
			data := bytes.Join([][]byte{mp4TestBox("ftyp", []byte("isom\x00\x00\x02\x00isommp42")), mp4TestBox("moov", track("vide"), tc.extra), mp4TestBox("mdat", []byte("soun"))}, nil)
			id := uploadOK(t, store, alice, data)
			owner, ok := alice.owner()
			ctx, release, found := store.AcquireForTurn(t.Context(), owner, ok, id)
			if !found {
				t.Fatal("staged file not found")
			}
			defer release()
			ctx = WithAutoAudio(ctx)
			if audioEnabled(ctx) != tc.wantAudio || audioMissing(ctx) == tc.wantAudio {
				t.Fatal("incorrect audio selection")
			}
			if !tc.wantAudio {
				return
			}
			body := []byte(strings.Replace(requestBody, "file-control", id, 1))
			if tc.name == "soundtrack" {
				wav := base64.StdEncoding.EncodeToString(pcmTestClip(12000))
				tr := audioMCPTransport(t, testAudioBlock("audio/wav", wav)+","+imageBlocks(1))
				out, err := runVideoFixture(ctx, body, newRemote(tr), func(payload []byte) ([]byte, error) {
					if !bytes.Contains(payload, []byte("function_call_output")) {
						return []byte(callBody), nil
					}
					if !bytes.Contains(payload, []byte(audioURLPrefix+wav)) {
						t.Fatal("missing audio replay")
					}
					return []byte(answerBody), nil
				})
				if err != nil || ojson.GetBytes(out, "output.0.modalities").Raw != `["frames","audio"]` {
					t.Fatalf("audio replay failed: %v", err)
				}
			}
			// A viewer that unexpectedly omits audio must not turn an audiovisual
			// request into a successful frame-only response.
			turns := 0
			_, err := runVideoFixture(ctx, body, newRemote(audioMCPTransport(t, imageBlocks(1))), func([]byte) ([]byte, error) {
				turns++
				return []byte(callBody), nil
			})
			if turns != 1 || !errors.Is(err, ErrAudioUnavailable) {
				t.Fatalf("turns=%d error=%v", turns, err)
			}
		})
	}
}
