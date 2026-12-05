package sandbox

import "testing"

func TestOnlyAnUnservedRouteCountsAsAMissingEndpoint(t *testing.T) {
	if isEndpointMissing(&APIError{StatusCode: 404, Body: `{"error":"sandbox not found"}`}) {
		t.Fatal("an unknown sandbox was reported as a missing endpoint")
	}
	if !isEndpointMissing(&APIError{StatusCode: 404, Body: "404 page not found"}) {
		t.Fatal("an unserved route was not reported as a missing endpoint")
	}
}
