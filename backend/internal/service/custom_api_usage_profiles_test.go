package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCustomUsageProfiles(t *testing.T) {
	profiles := []CustomAPIUsageProfile{
		{Models: []string{"video"}, Usage: CustomAPIUsage{Kind: "units", RequestPath: "ms", RequestDivide: 1000, ResponsePath: "duration", Divide: 1000, Unit: "second"}},
		{Models: []string{"text"}, Usage: CustomAPIUsage{Kind: "tokens", InputPath: "usage.in", OutputPath: "usage.out"}},
		{Models: []string{"image"}, Usage: CustomAPIUsage{Kind: "request"}},
	}
	route := testCustomAPI(t, customVideoAPI, func(a *CustomAPI) { a.UsageProfiles = profiles })
	video := route.UsageForModel("video")
	selected := route.WithUsage(video)
	expected := selected.Expect([]byte(`{"ms":2500}`))
	require.Equal(t, 2.5, expected.Units)
	require.Equal(t, 4.0, selected.Measure(expected, []byte(`{"duration":4000}`)).Units)
	token := route.WithUsage(route.UsageForModel("text"))
	require.Equal(t, 3, token.Measure(token.Expect(nil), []byte(`{"usage":{"in":3,"out":2}}`)).Input)
	require.Equal(t, 1.0, route.WithUsage(route.UsageForModel("image")).Expect(nil).Units)
	require.Equal(t, route.Usage, route.UsageForModel("Video"))
	// Persist and reload the snapshot, then mutate configuration and model.
	data, err := json.Marshal(CustomAPITaskData{UsageSnapshot: &video, Meter: expected})
	require.NoError(t, err)
	var saved CustomAPITaskData
	require.NoError(t, json.Unmarshal(data, &saved))
	route.Usage = CustomAPIUsage{Kind: "request"}
	route.UsageProfiles = nil
	require.Equal(t, 4.0, route.MeasureSnapshot(saved.UsageSnapshot, saved.Meter, []byte(`{"duration":4000}`)).Units)
	for _, invalid := range [][]CustomAPIUsageProfile{
		{{Models: nil, Usage: CustomAPIUsage{Kind: "request"}}},
		{{Models: []string{"bad model"}, Usage: CustomAPIUsage{Kind: "request"}}},
		{{Models: []string{"same", "same"}, Usage: CustomAPIUsage{Kind: "request"}}},
		{{Models: []string{"x"}, Usage: CustomAPIUsage{Kind: "units"}}},
	} {
		var api CustomAPI
		require.NoError(t, json.Unmarshal([]byte(customVideoAPI), &api))
		api.UsageProfiles = invalid
		_, err := compileCustomAPI(&api)
		require.Error(t, err)
	}
}

func TestCustomUsageProfileObservedAfterConfigurationChange(t *testing.T) {
	route := testCustomAPI(t, customVideoAPI)
	usage := CustomAPIUsage{Kind: "units", Unit: "second", ResponsePath: "ms", Divide: 1000}
	repo := &customAPITasks{}
	service := NewCustomUpstreamService(nil, repo, nil, nil, nil)
	task := &CustomAPITask{ID: 1, Model: "changed-query-model", State: CustomTaskRunning, Data: CustomAPITaskData{UsageSnapshot: &usage, Meter: route.WithUsage(usage).Expect(nil)}}
	route.Usage = CustomAPIUsage{Kind: "request"}
	done, err := service.ObserveTask(context.Background(), route, task, []byte(`{"status":"succeeded","ms":2500}`))
	require.NoError(t, err)
	require.True(t, done)
	require.Equal(t, 2.5, task.Data.Meter.Units)
	var invalid CustomAPIUsageProfile
	require.Error(t, json.Unmarshal([]byte(`{"models":["x"],"usage":{"kind":"request","responce_path":"wrong"}}`), &invalid))
}
