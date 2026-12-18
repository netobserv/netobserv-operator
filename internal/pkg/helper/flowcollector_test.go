package helper

import (
	"testing"

	flowslatest "github.com/netobserv/netobserv-operator/api/flowcollector/v1beta2"
	"github.com/netobserv/netobserv-operator/internal/pkg/manager"
	"github.com/stretchr/testify/assert"
)

func TestGetOperandsNamespace(t *testing.T) {
	fc := flowslatest.FlowCollector{}
	cfg := manager.Config{}

	// Default/fallback case: hardcoded netobserv
	ns := GetOperandsNamespace(&fc, &cfg)
	assert.Equal(t, "netobserv", ns)

	// Configured through manager
	cfg.DefaultOperandsNamespace = "from-manager"
	ns = GetOperandsNamespace(&fc, &cfg)
	assert.Equal(t, "from-manager", ns)

	// An existing installation exists
	fc.Annotations = map[string]string{
		"flows.netobserv.io/flowcollectorcontroller-namespace": "existing",
	}
	ns = GetOperandsNamespace(&fc, &cfg)
	assert.Equal(t, "existing", ns)

	// Configured via FC spec
	fc.Spec.Namespace = "from-spec"
	ns = GetOperandsNamespace(&fc, &cfg)
	assert.Equal(t, "from-spec", ns)
}
