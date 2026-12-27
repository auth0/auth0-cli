package cli

import (
	"context"
	"errors"
	"testing"

	"github.com/auth0/go-auth0/management"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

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
				List(gomock.Any()).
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

func TestRedeliverEventStreamCmd(t *testing.T) {
	t.Run("trims whitespace and skips empty delivery IDs", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		eventStreamAPI := mock.NewMockEventStreamAPI(ctrl)
		gomock.InOrder(
			eventStreamAPI.EXPECT().Redeliver(gomock.Any(), "est_123", "evt_a").Return(nil),
			eventStreamAPI.EXPECT().Redeliver(gomock.Any(), "est_123", "evt_b").Return(nil),
			eventStreamAPI.EXPECT().Redeliver(gomock.Any(), "est_123", "evt_c").Return(nil),
		)

		c := &cli{
			api:      &auth0.API{EventStream: eventStreamAPI},
			renderer: testRenderer(),
		}

		cmd := redeliverEventStreamCmd(c)
		cmd.SetArgs([]string{"est_123", " evt_a , evt_b , , evt_c , "})

		require.NoError(t, cmd.Execute())
	})

	t.Run("returns non-interactive error when delivery IDs are only whitespace and commas", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		eventStreamAPI := mock.NewMockEventStreamAPI(ctrl)

		c := &cli{
			api:      &auth0.API{EventStream: eventStreamAPI},
			renderer: testRenderer(),
			noInput:  true,
		}

		cmd := redeliverEventStreamCmd(c)
		cmd.SetArgs([]string{"est_123", " , , "})

		err := cmd.Execute()
		assert.EqualError(t, err, "missing delivery IDs in non-interactive mode: pass them as the second argument, for example `evt_abc123,evt_def456`")
	})

	t.Run("redelivers comma-separated delivery IDs without whitespace", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		eventStreamAPI := mock.NewMockEventStreamAPI(ctrl)
		gomock.InOrder(
			eventStreamAPI.EXPECT().Redeliver(gomock.Any(), "est_123", "evt_a").Return(nil),
			eventStreamAPI.EXPECT().Redeliver(gomock.Any(), "est_123", "evt_b").Return(nil),
		)

		c := &cli{
			api:      &auth0.API{EventStream: eventStreamAPI},
			renderer: testRenderer(),
		}

		cmd := redeliverEventStreamCmd(c)
		cmd.SetArgs([]string{"est_123", "evt_a,evt_b"})

		require.NoError(t, cmd.Execute())
	})
}

func TestRedeliverManyEventStreamCmd(t *testing.T) {
	t.Run("trims whitespace and skips empty event types", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		eventStreamAPI := mock.NewMockEventStreamAPI(ctrl)
		eventStreamAPI.EXPECT().
			RedeliverMany(gomock.Any(), "est_123", gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, req *management.BulkRedeliverRequest, _ ...management.RequestOption) error {
				require.NotNil(t, req.EventTypes)
				assert.Equal(t, []string{"user.created", "user.deleted", "user.updated"}, *req.EventTypes)
				return nil
			})

		c := &cli{
			api:      &auth0.API{EventStream: eventStreamAPI},
			renderer: testRenderer(),
		}

		cmd := redeliverManyEventStreamCmd(c)
		cmd.SetArgs([]string{"est_123", "--type", " user.created , user.deleted , , user.updated , "})

		require.NoError(t, cmd.Execute())
	})

	t.Run("rejects --type containing only whitespace and commas", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		eventStreamAPI := mock.NewMockEventStreamAPI(ctrl)

		c := &cli{
			api:      &auth0.API{EventStream: eventStreamAPI},
			renderer: testRenderer(),
		}

		cmd := redeliverManyEventStreamCmd(c)
		cmd.SetArgs([]string{"est_123", "--type", " , , "})

		err := cmd.Execute()
		var usageErr usageError
		require.ErrorAs(t, err, &usageErr)
		assert.Equal(t, "invalid_flag_value", usageErr.reason)
		assert.ErrorContains(t, err, "invalid --type value")
	})

	t.Run("omits event types when --type is not provided", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		eventStreamAPI := mock.NewMockEventStreamAPI(ctrl)
		eventStreamAPI.EXPECT().
			RedeliverMany(gomock.Any(), "est_123", gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, req *management.BulkRedeliverRequest, _ ...management.RequestOption) error {
				assert.Nil(t, req.EventTypes)
				return nil
			})

		c := &cli{
			api:      &auth0.API{EventStream: eventStreamAPI},
			renderer: testRenderer(),
		}

		cmd := redeliverManyEventStreamCmd(c)
		cmd.SetArgs([]string{"est_123"})

		require.NoError(t, cmd.Execute())
	})

	t.Run("omits event types when --type is empty", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		eventStreamAPI := mock.NewMockEventStreamAPI(ctrl)
		eventStreamAPI.EXPECT().
			RedeliverMany(gomock.Any(), "est_123", gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, req *management.BulkRedeliverRequest, _ ...management.RequestOption) error {
				assert.Nil(t, req.EventTypes)
				return nil
			})

		c := &cli{
			api:      &auth0.API{EventStream: eventStreamAPI},
			renderer: testRenderer(),
		}

		cmd := redeliverManyEventStreamCmd(c)
		cmd.SetArgs([]string{"est_123", "--type="})

		require.NoError(t, cmd.Execute())
	})
}
