package service

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestNativeSearchObservationOpenAI(t *testing.T) {
	o := &upstreamResponseModelObserver{search: newNativeSearchObservation(&Account{Platform: PlatformOpenAI})}
	o.ObserveOpenAI([]byte(`{"tools":[{"type":"web_search"}],"status":"completed","output":[]}`), "")
	require.Empty(t, o.search.measures())
	item := `{"type":"web_search_call","id":"call-a","status":"completed"}`
	o.ObserveOpenAI([]byte(`{"item_id":"call-a"}`), "response.web_search_call.completed")
	o.ObserveOpenAI([]byte(`{"item":`+item+`}`), "response.output_item.done")
	require.Equal(t, []nativeSearchMeasure{{"call", "lower_bound", 1}}, o.search.measures())
	o.ObserveOpenAI([]byte(`{"response":{"status":"completed","output":[`+item+`,{"id":"b","type":"web_search_call","status":"completed"},{"type":"web_search_call","id":"c","status":"failed"},{"type":"function_call","name":"web_search","status":"completed"}]}}`), "response.completed")
	require.Equal(t, []nativeSearchMeasure{{"call", "completed_call_ids", 2}}, o.search.measures())
	o.ObserveOpenAI([]byte(`{"status":"completed","output":[{"type":"web_search_call","status":"completed"}]}`), "")
	require.Equal(t, "lower_bound", o.search.measures()[0].evidence)
}
func TestNativeSearchObservationQwen(t *testing.T) {
	o := &upstreamResponseModelObserver{search: newNativeSearchObservation(&Account{Platform: PlatformQwen})}
	for _, body := range []string{`{"usage":{"plugins":{"search":{"count":1}}}}`, `{"usage":{"x_tools":{"search":{"count":1}}}}`, `{"response":{"usage":{"x_tools":{"web_search":{"count":1}}}}}`} {
		o.ObserveOpenAI([]byte(body), "")
	}
	require.Equal(t, []nativeSearchMeasure{{"intent", "intent_only", 1}}, o.search.measures())
	o.ObserveOpenAI([]byte(`{"response":{"tool_usage":{"web_search":{"num_requests":2}}}}`), "response.completed")
	o.ObserveAnthropic([]byte(`{"usage":{"server_tool_use":{"web_search_requests":2}}}`))
	require.Equal(t, []nativeSearchMeasure{{"request", "request_count_only", 2}, {"intent", "intent_only", 1}}, o.search.measures())
	for _, v := range []string{"-1", "0.9", `"9"`, "1e20"} {
		o.ObserveAnthropic([]byte(`{"message":{"usage":{"server_tool_use":{"web_search_requests":` + v + `}}}}`))
	}
	require.EqualValues(t, 2, o.search.requests)
}
func TestNativeSearchObservationGemini(t *testing.T) {
	o := &upstreamResponseModelObserver{search: newNativeSearchObservation(&Account{Platform: PlatformGemini})}
	body := `{"modelVersion":"gemini-3-flash","candidates":[{"groundingMetadata":{"webSearchQueries":["query A","query A","  ","query B"],"groundingChunks":[{"web":{"uri":"example.invalid"}}]}}]}`
	o.ObserveGemini([]byte(`{"response":` + body + `}`))
	o.ObserveGemini([]byte(body))
	require.Equal(t, []nativeSearchMeasure{{"unique_query", "lower_bound", 2}}, o.search.measures())
	for _, tc := range []struct {
		model string
		want  nativeSearchMeasure
	}{{"gemini-2.5-flash", nativeSearchMeasure{"grounded_prompt", "observed", 1}}, {"gemini-4", nativeSearchMeasure{"unique_query", "lower_bound", 0}}, {"alias", nativeSearchMeasure{"grounding_signal", "unknown_model_family", 1}}} {
		obs := &upstreamResponseModelObserver{search: newNativeSearchObservation(&Account{Platform: PlatformGemini})}
		obs.ObserveGemini([]byte(fmt.Sprintf(`{"modelVersion":%q}`, tc.model)))
		obs.ObserveGemini([]byte(`{"candidates":[{"groundingMetadata":{"groundingChunks":[{"maps":{"uri":"map"}}]}}]}`))
		require.Empty(t, obs.search.measures())
		obs.ObserveGemini([]byte(`{"candidates":[{"groundingMetadata":{"groundingChunks":[{"web":{"uri":"a"}},{"web":{"uri":"b"}},{"web":{"uri":"c"}},{"web":{"uri":"d"}},{"web":{"uri":"e"}}]}}]}`))
		require.Equal(t, []nativeSearchMeasure{tc.want}, obs.search.measures())
	}
}
func TestNativeSearchObservationBoundAndIsolation(t *testing.T) {
	a := &Account{Platform: PlatformOpenAI, ID: 42}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	finish := beginNativeSearchObservation(context.Background(), c, a)
	defer finish()
	o := upstreamResponseModelObserverFromContext(c)
	for i := 0; i <= maxNativeSearchKeys; i++ {
		o.search.add(fmt.Sprint(i))
	}
	require.Len(t, o.search.keys, maxNativeSearchKeys)
	require.True(t, o.search.capped)
	resetNativeSearchAttempt(c, a)
	require.Empty(t, upstreamResponseModelObserverFromContext(c).search.measures())
	require.Nil(t, newNativeSearchObservation(&Account{Platform: PlatformGrok}))
	require.Nil(t, newNativeSearchObservation(&Account{Platform: PlatformOpenAI, gatewayProtocolSource: a}))
}

func TestNativeSearchObservationOptionalOnUninstrumentedRoutes(t *testing.T) {
	var o *upstreamResponseModelObserver
	require.NotPanics(t, func() {
		o.ObserveAnthropic([]byte(`{"usage":{"server_tool_use":{"web_search_requests":1}}}`))
		o.ObserveGemini([]byte(`{"modelVersion":"gemini-3"}`))
		o.ObserveOpenAI([]byte(`{"item_id":"a"}`), "response.web_search_call.completed")
	})
}
