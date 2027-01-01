package openaivideo

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"testing"
)

func TestHasBridgeFileReference(t *testing.T) {
	for _, v := range []string{
		`{"input":[{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":"file-cvx-dead"}]}]}`,
		`{"type":"response.create","input":[{"type":"input_file","file_id":"file-cvx-"}]}`,
		`{"response":{"input":[{"type":"message","content":[{"f\u0069le_id":"\u0066ile-cvx-?broken!"}]}]}}`,
		`{"input":[{"type":"function_call_output","output":[{"type":"input_audio","file_id":"file-cvx-..//"}]}]}`,
		`{"messages":[{"role":"user","content":[{"type":"file","file":{"FILE_ID":" file-cvx-? "}}]}]}`,
		`{"file_id":"normal","file_id":"file-cvx-other"}`,
	} {
		if !HasBridgeFileReference([]byte(v)) {
			t.Errorf("missed reserved ID in %s", v)
		}
	}
	for _, v := range []string{
		`{"input":"file-cvx-dead"}`,
		`{"input":[{"content":[{"type":"input_text","text":"{\"file_id\":\"file-cvx-fake\"}"}]}]}`,
		`{"tools":[{"type":"function","name":"video_read","parameters":{"file_id":"file-cvx-fake"}}]}`,
		`{"input":[{"type":"function_call","name":"video_read","arguments":{"file_id":"file-cvx-test"}}]}`,
		`{"input":[{"type":"custom_tool_call","input":{"file_id":"file-cvx-test"}}]}`,
		`{"input":[{"type":"input_video_reference","file_id":"file-control"}]}`,
		`{"metadata":{"file_id":"file-cvx-pseudo"},"file_id":"file-new"}`,
		`{"file_id":"other-file-cvx-test"}`,
	} {
		if HasBridgeFileReference([]byte(v)) {
			t.Errorf("false match in %s", v)
		}
	}
}

func TestIsMP4Upload(t *testing.T) {
	for _, tc := range []struct {
		name, mime, field string
		want              bool
	}{
		{"sample.Mp4", "application/octet-stream", "file", true},
		{"video.bin", "Video/MP4; codecs=h264", "file", true},
		{"sample.webm", "video/webm", "file", true},
		{"video.bin", "application/mp4", "file", true},
		{"track.wav", "audio/wav", "file", false},
		{"track.m4a", "audio/mp4", "file", false},
		{"sample.mp4.doc", "application/octet-stream", "file", false},
		{"sample.mp4", "video/mp4", "thumbnail", false},
	} {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		if err := mw.WriteField("purpose", "sample.mp4"); err != nil {
			t.Fatal(err)
		}
		p, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {`form-data; name="` + tc.field + `"; filename="` + tc.name + `"`},
			"Content-Type":        {tc.mime},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Write([]byte("video/mp4")); err != nil {
			t.Fatal(err)
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		if IsMP4Upload(mw.FormDataContentType(), buf.Bytes()) != tc.want {
			t.Errorf("%s %s %s misclassified", tc.name, tc.mime, tc.field)
		}
	}
	for _, ct := range []string{"application/json", "video/mp4", "multipart/form-data", "multipart/form-data; boundary=b"} {
		if IsMP4Upload(ct, []byte("file.mp4")) {
			t.Errorf("accepted invalid body for %s", ct)
		}
	}
}

func TestNoCrossAccountReplayAfterUpload(t *testing.T) {
	ctx := WithFile(t.Context(), "file-control", []byte("control"))
	_, err := runVideoFixture(ctx, []byte(requestBody), new(fakeViewer), func([]byte) ([]byte, error) {
		// A callback cannot turn a failure after upload into a replayable one.
		return nil, NewPreUploadStatusError(http.StatusTooManyRequests, nil, []byte("private"))
	})
	status, ok := errors.AsType[UpstreamStatusError](err)
	if !ok || status.BeforeUpload() || !status.IsRequestStop() || len(status.ResponseBody()) > 0 {
		t.Fatalf("expected non-replayable failure, got %v", err)
	}
}

func TestHasBridgeFileReferenceLargeHistory(t *testing.T) {
	for _, n := range []int{0, 127, 128, 129} {
		pad := string(bytes.Repeat([]byte("A"), 1<<20)) + string(bytes.Repeat([]byte("-"), n))
		for _, tc := range []struct {
			suffix string
			want   bool
		}{
			{`"file_id":"file-cvx-reserved"`, true},
			{`"file_id":"file\u002dcvx-reserved"`, true},
			{`"file_id":"file-other"`, false},
			{`"metadata":{"file_id":"file-cvx-reserved"}`, false},
		} {
			raw := `{"pad":"` + pad + `",` + tc.suffix + `}`
			if HasBridgeFileReference([]byte(raw)) != tc.want {
				t.Fatalf("routing changed after %d dashes for %s", n, tc.suffix)
			}
		}
	}
}
