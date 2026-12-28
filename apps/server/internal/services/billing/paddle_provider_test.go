package billing

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Through the real client: what counts is what Paddle is asked and how its
// answer is read.
func TestThePaymentsOfASubscriptionAreReadFromPaddle(t *testing.T) {
	t.Parallel()
	const totals = `"details":{"totals":{"grand_total":"1900"}}`
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		query := request.URL.Query()
		require.Equal(t, []string{"sub_1"}, query["subscription_id"])
		require.Equal(t, []string{"adjustment"}, query["include"])
		require.NotContains(t, query, "status", "Paddle takes one list with commas, and the SDK would send two parameters")
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"data":[
			{"id":"txn_done","status":"completed",` + totals + `},
			{"id":"txn_fresh","status":"paid",` + totals + `},
			{"id":"txn_back","status":"completed",` + totals + `,"adjustments":[{"action":"refund","type":"full","status":"pending_approval"}]},
			{"id":"txn_turned_down","status":"completed",` + totals + `,"adjustments":[{"action":"refund","type":"full","status":"rejected"}]},
			{"id":"txn_open","status":"ready",` + totals + `},
			{"id":"txn_closed","status":"canceled",` + totals + `}
		],"meta":{"request_id":"r","pagination":{"per_page":30,"has_more":false}}}`))
	}))
	t.Cleanup(server.Close)
	api, err := newPaddleAPI(PaddleConfig{Environment: "sandbox", APIKey: "pdl_sdbx_apikey_test", APIBaseURL: server.URL})
	require.NoError(t, err)
	payments, err := (&paddleProvider{api: api, now: time.Now}).Payments(t.Context(), "sub_1")
	require.NoError(t, err)
	require.Equal(t, []Payment{
		{ID: "txn_done", Amount: 1900, Refundable: true},
		{ID: "txn_fresh", Amount: 1900},
		{ID: "txn_back", Amount: 1900, Refundable: true, GivenBack: true},
		{ID: "txn_turned_down", Amount: 1900, Refundable: true},
	}, payments)
}
