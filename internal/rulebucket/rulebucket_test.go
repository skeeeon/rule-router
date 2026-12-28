package rulebucket

import (
	"context"
	"slices"
	"testing"

	"github.com/nats-io/nats.go/jetstream"
)

type fakeJS struct {
	jetstream.JetStream
	refuse *jetstream.APIError // answer to a bucket without a size
	sizes  []int64             // of every attempt
}

func (f *fakeJS) CreateKeyValue(_ context.Context, cfg jetstream.KeyValueConfig) (jetstream.KeyValue, error) {
	f.sizes = append(f.sizes, cfg.MaxBytes)
	if f.refuse != nil && cfg.MaxBytes == 0 {
		return nil, f.refuse
	}
	return nil, nil
}

func TestCreate(t *testing.T) {
	for name, tc := range map[string]struct {
		refuse  *jetstream.APIError
		sizes   []int64
		wantErr bool
	}{
		"no size unless asked":   {nil, []int64{0}, false},
		"a size when asked":      {&jetstream.APIError{ErrorCode: 10113}, []int64{0, maxBytes}, false},
		"another error is final": {&jetstream.APIError{ErrorCode: 10047}, []int64{0}, true},
	} {
		t.Run(name, func(t *testing.T) {
			js := &fakeJS{refuse: tc.refuse}
			_, err := Create(context.Background(), js, "rules")
			if (err != nil) != tc.wantErr || !slices.Equal(js.sizes, tc.sizes) {
				t.Errorf("sizes %v, err %v; want %v, error %v", js.sizes, err, tc.sizes, tc.wantErr)
			}
		})
	}
}
