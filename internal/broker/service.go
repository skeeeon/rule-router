package broker

import (
	"strings"

	"rule-router/internal/natsservice"
)

// serviceName is what every rule-router process registers as on NATS micro
// discovery. A constant, because a shared name is what lets one
// $SRV.PING.rule-router find every instance.
const serviceName = "rule-router"

// RegisterService announces this process on the NATS micro discovery protocol
// ($SRV.PING, $SRV.INFO, $SRV.STATS): name, version, host, enabled features and
// start time. It adds no endpoints — identity only — so micro answers all three
// verbs by itself.
//
// Never fatal: discovery must not be a dependency of routing, so a failure is
// logged and the process carries on. A credential refused $SRV.> fails
// asynchronously instead, through handleAsyncError. Close stops the service.
//
// code is the instance's Thing code (config `code`), or "" off the platform.
func (b *NATSBroker) RegisterService(version string, features []string, code string) {
	svc, err := natsservice.Add(b.natsConn, serviceName, version,
		"Rule-based message routing for NATS",
		serviceMetadata(features, code))
	if err != nil {
		b.logger.Warn("NATS service discovery registration failed, continuing without it", "error", err)
		return
	}
	b.service = svc
}

// serviceMetadata is the discovery metadata besides host: the enabled
// features, and "code" when the instance has a Thing code. The platform's
// services use the same key, so the console can show a running rule-router
// on its Thing.
func serviceMetadata(features []string, code string) map[string]string {
	md := map[string]string{"features": strings.Join(features, ",")}
	if code != "" {
		md["code"] = code
	}
	return md
}
