package retention

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestConcurrentRequestsKeepTheirOwnPolicy(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		for _, enabled := range []bool{false, true} {
			wg.Add(1)
			go func(enabled bool) {
				defer wg.Done()
				ctx := WithPolicy(t.Context(), enabled)
				h := WrapHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if Enabled(r.Context()) {
						t.Error("restricted request reached stateful handler")
					}
					w.WriteHeader(204)
				}))
				r := httptest.NewRequest("POST", "/v1/storage/upload", nil).WithContext(ctx)
				r.Header.Set("X-Zero-Data-Retention", "false")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if (w.Code == 204) == enabled {
					t.Errorf("enabled=%v code=%d", enabled, w.Code)
				}
			}(enabled)
		}
	}
	wg.Wait()
}

func TestPolicyLookupFailureIsClosedAndSettingsRemainReachable(t *testing.T) {
	SetResolver(func(context.Context) (bool, error) { return false, errors.New("offline") })
	t.Cleanup(func() { SetResolver(nil) })
	if !Enabled(t.Context()) {
		t.Fatal("lookup failure allowed retention")
	}
	for _, method := range []string{"GetDataRetention", "UpdateDataRetention"} {
		if !AllowedPath("POST", "/everstack.config.v1.ConfigService/"+method) {
			t.Fatal("owner locked out")
		}
	}
}
