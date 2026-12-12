package audit

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/mitchellh/mapstructure"
	"github.com/raystack/frontier/core/webhook"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestStructPB(t *testing.T) {
	input := make(map[string]any)
	input["key"] = "value"
	input["data"] = map[string]any{
		"key2": "value2",
	}

	result, err := structpb.NewStruct(input)
	assert.NoError(t, err)
	assert.NotNil(t, result)

	// map of string fails
	input["data2"] = map[string]string{
		"key3": "value3",
	}
	_, err = structpb.NewStruct(input)
	assert.Error(t, err)
	delete(input, "data2")

	now := time.Now()
	logDecoded := map[string]any{}
	err = mapstructure.Decode(&Log{
		Source: "source",
		Target: Target{
			ID:   "target-id",
			Type: "target-type",
		},
		Actor: Actor{
			ID:   "actor-id",
			Type: "actor-type",
			Name: "actor-name",
		},
		Metadata:  map[string]string{},
		Action:    "action",
		ID:        "id",
		CreatedAt: now,
	}, &logDecoded)
	assert.NoError(t, err)
	assert.NotNil(t, logDecoded)
}

func TestTransformToEventData(t *testing.T) {
	now := time.Now()
	type args struct {
		l *Log
	}
	tests := []struct {
		name string
		args args
		want map[string]any
	}{
		{
			name: "should decode everything except metadata",
			args: args{
				l: &Log{
					Source: "source",
					Target: Target{
						ID:   "target-id",
						Type: "target-type",
					},
					Actor: Actor{
						ID:   "actor-id",
						Type: "actor-type",
						Name: "actor-name",
					},
					Metadata:  map[string]string{},
					Action:    "action",
					ID:        "id",
					CreatedAt: now,
				},
			},
			want: map[string]any{
				"source":   "source",
				"target":   map[string]any{"id": "target-id", "type": "target-type"},
				"actor":    map[string]any{"id": "actor-id", "type": "actor-type", "name": "actor-name"},
				"metadata": map[string]any{},
			},
		},
		{
			name: "should decode metadata correctly",
			args: args{
				l: &Log{
					Source: "source",
					Metadata: map[string]string{
						"key": "value",
					},
				},
			},
			want: map[string]any{
				"source": "source",
				"actor":  map[string]any{},
				"target": map[string]any{},
				"metadata": map[string]any{
					"key": "value",
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := TransformToEventData(tt.args.l)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("TransformToEventData() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

type recordingRepository struct {
	NoopRepository
	actions []string
}

func (r *recordingRepository) Create(_ context.Context, l *Log) error {
	r.actions = append(r.actions, l.Action)
	return nil
}

type recordingPublisher struct {
	actions []string
}

func (p *recordingPublisher) Publish(_ context.Context, l Log) {
	p.actions = append(p.actions, l.Action)
}

type recordingWebhooks struct {
	actions []string
}

func (w *recordingWebhooks) Publish(_ context.Context, e webhook.Event) error {
	w.actions = append(w.actions, e.Action)
	return nil
}

func TestServiceCreateKeepsIgnoredActionsOffThePublisher(t *testing.T) {
	repository := &recordingRepository{}
	publisher := &recordingPublisher{}
	webhooks := &recordingWebhooks{}
	s := NewService("frontier", repository, webhooks,
		WithLogPublisher(publisher),
		WithIgnoreList([]string{ProspectCreatedEvent.String()}),
	)

	require.NoError(t, s.Create(context.Background(), &Log{Action: ProspectCreatedEvent.String()}))
	require.NoError(t, s.Create(context.Background(), &Log{Action: OrgCreatedEvent.String()}))

	both := []string{ProspectCreatedEvent.String(), OrgCreatedEvent.String()}
	assert.Equal(t, both, repository.actions)
	assert.Equal(t, []string{OrgCreatedEvent.String()}, publisher.actions)
	assert.Equal(t, both, webhooks.actions)
}
