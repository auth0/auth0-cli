package cli

import (
	"context"
	"errors"
	"testing"

	"github.com/auth0/go-auth0/management"
	"github.com/spf13/cobra"
	"go.uber.org/mock/gomock"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/auth0"
	"github.com/auth0/auth0-cli/internal/auth0/mock"
)

func TestPromptForDeliveryIDsNoInputGuard(t *testing.T) {
	c := &cli{}
	c.noInput = true // Non-interactive mode.

	ids, err := promptForDeliveryIDs(&cobra.Command{}, c, "est_some-stream-id")

	assert.Nil(t, ids)
	assert.EqualError(t, err, "missing delivery IDs in non-interactive mode: pass them as the second argument, for example `evt_abc123,evt_def456`")
}

func TestEventStreamPickerOptions(t *testing.T) {
	tests := []struct {
		name         string
		eventStreams []*management.EventStream
		apiError     error
		assertOutput func(t testing.TB, options pickerOptions)
		assertError  func(t testing.TB, err error)
	}{
		{
			name: "happy path",
			eventStreams: []*management.EventStream{
				{
					ID:   auth0.String("some-id-1"),
					Name: auth0.String("some-name-1"),
				},
				{
					ID:   auth0.String("some-id-2"),
					Name: auth0.String("some-name-2"),
				},
			},
			assertOutput: func(t testing.TB, options pickerOptions) {
				assert.Len(t, options, 2)
				assert.Equal(t, "some-name-1 (some-id-1)", options[0].label)
				assert.Equal(t, "some-id-1", options[0].value)
				assert.Equal(t, "some-name-2 (some-id-2)", options[1].label)
				assert.Equal(t, "some-id-2", options[1].value)
			},
			assertError: func(t testing.TB, err error) {
				t.Fail()
			},
		},
		{
			name:         "no event streams",
			eventStreams: []*management.EventStream{},
			assertOutput: func(t testing.TB, options pickerOptions) {
				t.Fail()
			},
			assertError: func(t testing.TB, err error) {
				assert.ErrorContains(t, err, "there are currently no event streams to choose from. Create one by running: `auth0 event-streams create`")
			},
		},
		{
			name:     "API error",
			apiError: errors.New("error"),
			assertOutput: func(t testing.TB, options pickerOptions) {
				t.Fail()
			},
			assertError: func(t testing.TB, err error) {
				assert.Error(t, err)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			eventStreamAPI := mock.NewMockEventStreamAPI(ctrl)
			eventStreamAPI.EXPECT().
				List(gomock.Any(), gomock.Any()).
				Return(&management.EventStreamList{
					EventStreams: test.eventStreams}, test.apiError)

			cli := &cli{
				api: &auth0.API{EventStream: eventStreamAPI},
			}

			options, err := cli.eventStreamPickerOptions(context.Background())

			if err != nil {
				test.assertError(t, err)
			} else {
				test.assertOutput(t, options)
			}
		})
	}
}

func TestEventStreamPickerOptionsPagination(t *testing.T) {
	t.Run("follows checkpoint pagination across pages", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		eventStreamAPI := mock.NewMockEventStreamAPI(ctrl)
		gomock.InOrder(
			eventStreamAPI.EXPECT().
				List(gomock.Any(), gomock.Any()).
				Return(&management.EventStreamList{
					EventStreams: []*management.EventStream{
						{ID: auth0.String("est_1"), Name: auth0.String("first")},
					},
					List: management.List{Next: "checkpoint-2"},
				}, nil),
			eventStreamAPI.EXPECT().
				List(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(&management.EventStreamList{
					EventStreams: []*management.EventStream{
						{ID: auth0.String("est_2"), Name: auth0.String("second")},
					},
				}, nil),
		)

		cli := &cli{
			api: &auth0.API{EventStream: eventStreamAPI},
		}

		options, err := cli.eventStreamPickerOptions(context.Background())

		require.NoError(t, err)
		require.Len(t, options, 2)
		assert.Equal(t, "est_1", options[0].value)
		assert.Equal(t, "est_2", options[1].value)
	})

	t.Run("propagates an error on a later page", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		eventStreamAPI := mock.NewMockEventStreamAPI(ctrl)
		gomock.InOrder(
			eventStreamAPI.EXPECT().
				List(gomock.Any(), gomock.Any()).
				Return(&management.EventStreamList{
					EventStreams: []*management.EventStream{
						{ID: auth0.String("est_1"), Name: auth0.String("first")},
					},
					List: management.List{Next: "checkpoint-2"},
				}, nil),
			eventStreamAPI.EXPECT().
				List(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(nil, errors.New("boom")),
		)

		cli := &cli{
			api: &auth0.API{EventStream: eventStreamAPI},
		}

		_, err := cli.eventStreamPickerOptions(context.Background())

		assert.ErrorContains(t, err, "boom")
	})
}

func TestListEventStreamsCmdPagination(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	eventStreamAPI := mock.NewMockEventStreamAPI(ctrl)
	gomock.InOrder(
		eventStreamAPI.EXPECT().
			List(gomock.Any(), gomock.Any()).
			Return(&management.EventStreamList{
				EventStreams: []*management.EventStream{
					{ID: auth0.String("est_1"), Name: auth0.String("first")},
				},
				List: management.List{Next: "checkpoint-2"},
			}, nil),
		eventStreamAPI.EXPECT().
			List(gomock.Any(), gomock.Any(), gomock.Any()).
			Return(&management.EventStreamList{
				EventStreams: []*management.EventStream{
					{ID: auth0.String("est_2"), Name: auth0.String("second")},
				},
			}, nil),
	)

	cli := &cli{
		api:      &auth0.API{EventStream: eventStreamAPI},
		renderer: testRenderer(),
	}

	cmd := listEventStreamsCmd(cli)
	cmd.SetArgs([]string{})

	assert.NoError(t, cmd.Execute())
}
