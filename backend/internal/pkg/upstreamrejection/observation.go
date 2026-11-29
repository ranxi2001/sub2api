// Package upstreamrejection selects a rule from explicitly attributed HTTP
// error evidence. It has no gateway integration, I/O or billing behavior.
package upstreamrejection

import (
	"errors"
	"unicode/utf8"
)

// MaxBodyBytes bounds the already-read body accepted by this package. Callers
// must bound their own reads; this package never reads or truncates a stream.
const MaxBodyBytes = 8 << 10

// Source describes provenance, not an HTTP status or a provider fault verdict.
type Source string

const (
	SourceUnknown   Source = ""
	SourceProvider  Source = "provider"
	SourceSynthetic Source = "synthetic"
)

// BodyState must reflect read integrity at the original response boundary.
type BodyState string

const (
	BodyUnknown   BodyState = ""
	BodyComplete  BodyState = "complete"
	BodyTruncated BodyState = "truncated"
	BodyReadError BodyState = "read_error"
)

// Observation describes one response, not a request-level billing decision.
// SourceProvider is a caller attestation that the bytes/status came from the
// intended provider. An arbitrary *http.Response, proxy page, rewritten client
// error or UpstreamFailoverError is insufficient proof; use SourceUnknown when
// attribution cannot be established. No helper infers provenance from status.
type Observation struct {
	Source           Source
	ResponseReceived bool
	// HTTPStatus is the original HTTP status, never an SSE semantic status.
	HTTPStatus int
	// Body is borrowed only for Match; it must not be mutated during the call.
	// Supply HTTP error content, not generated text or an SSE error frame.
	Body      []byte
	BodyState BodyState
}

type evidence struct {
	eligible        bool
	status          int
	bodyState       BodyState
	keywordsAllowed bool
}

// normalizeEvidence deliberately discards all apparent status/content evidence
// when provenance or response presence is unproven. It retains no body bytes.
func normalizeEvidence(in Observation) (evidence, error) {
	switch in.Source {
	case SourceUnknown, SourceProvider, SourceSynthetic:
	default:
		return evidence{}, errors.New("invalid response source")
	}
	if in.Source != SourceProvider || !in.ResponseReceived {
		return evidence{}, nil
	}
	if in.HTTPStatus < 100 || in.HTTPStatus > 599 {
		return evidence{}, errors.New("invalid original HTTP status")
	}
	if len(in.Body) > MaxBodyBytes {
		return evidence{}, errors.New("response body exceeds match limit")
	}
	switch in.BodyState {
	case BodyUnknown, BodyComplete, BodyTruncated, BodyReadError:
	default:
		return evidence{}, errors.New("invalid response body state")
	}
	return evidence{
		eligible:        in.HTTPStatus >= 400,
		status:          in.HTTPStatus,
		bodyState:       in.BodyState,
		keywordsAllowed: in.BodyState == BodyComplete && utf8.Valid(in.Body),
	}, nil
}
