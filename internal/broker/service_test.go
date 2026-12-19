package broker

import "testing"

// "code" is the key the platform's console joins a running service to its
// Thing on. It is there only when the instance has one.
func TestServiceMetadata(t *testing.T) {
	md := serviceMetadata([]string{"router", "gateway"}, "RR-01")
	if md["features"] != "router,gateway" || md["code"] != "RR-01" {
		t.Errorf("metadata = %v, want features router,gateway and code RR-01", md)
	}
	if _, ok := serviceMetadata([]string{"router"}, "")["code"]; ok {
		t.Error("metadata has a code key with no code configured")
	}
}
