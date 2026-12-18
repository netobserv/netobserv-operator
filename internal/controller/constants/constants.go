// Package constants defines some values that are shared across multiple packages
package constants

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
)

const (
	OperatorName        = "netobserv-operator"
	ControllerName      = "netobserv-controller-manager"
	WebhookPort         = 9443
	OperatorMetricsPort = 8443
	K8sAPIServerPort    = 6443
	CPMetricsPort       = 9002
	// DNSPort is the port used by the default kubernetes DNS (CoreDNS / kube-dns) pods,
	// OpenShiftDNSPort the one used by the OpenShift DNS (dns-default) pods
	DNSPort          = 53
	OpenShiftDNSPort = 5353

	FLPName                  = "flowlogs-pipeline"
	FLPShortName             = "flp"
	FLPPortName              = "flp" // must be <15 chars
	FLPMetricsSvcName        = FLPName + "-prom"
	FLPTransfoName           = FLPName + "-transformer"
	FLPTransfoMetricsSvcName = FLPTransfoName + "-prom"
	FLPMetricsPort           = 9401
	FLPInformerMetricsPort   = 9091
	PluginName               = "netobserv-plugin"
	StaticPluginName         = "netobserv-plugin-static"
	PluginShortName          = "plugin"
	LokiDev                  = "loki"

	// EBPFAgentName and other constants for it
	EBPFAgentName                     = "netobserv-ebpf-agent"
	EBPFAgentMetricsSvcName           = "ebpf-agent-svc-prom"
	EBPFAgentMetricsSvcMonitoringName = "ebpf-agent-svc-monitor"
	EBPFAgentPromAlertRule            = "ebpf-agent-prom-alert"
	EBPFPrivilegedNSSuffix            = "-privileged"
	EBPFServiceAccount                = EBPFAgentName
	EBPFSecurityContext               = EBPFAgentName
	EBPFMetricPort                    = 9400

	OpenShiftCertificateAnnotation        = "service.beta.openshift.io/serving-cert-secret-name"
	OpenShiftReqSCCAnnotation             = "openshift.io/required-scc"
	OpenShiftReqSCCAnnotationDefaultValue = "restricted-v2"

	// PodConfigurationDigest is an annotation name to facilitate pod restart after
	// any external configuration change
	AnnotationDomain        = "flows.netobserv.io"
	PodConfigurationDigest  = AnnotationDomain + "/config-digest"
	PodWatchedSuffix        = AnnotationDomain + "/watched-"
	ConversionAnnotation    = AnnotationDomain + "/conversion-data"
	NamespaceCopyAnnotation = AnnotationDomain + "/copied-from"

	TokensPath = "/var/run/secrets/tokens/"

	ClusterNameLabelName = "K8S_ClusterName"

	KubeSystemNamespace             = "kube-system"
	OpenShiftAPIServerNamespace     = "openshift-apiserver"
	OpenShiftKubeAPIServerNamespace = "openshift-kube-apiserver"
	OpenShiftMonitoringNamespace    = "openshift-monitoring"
	MonitoringServiceAccount        = "prometheus-k8s"
	OpenShiftUWMonitoringNamespace  = "openshift-user-workload-monitoring"
	OpenShiftConsoleNamespace       = "openshift-console"
	OpenShiftDNSNamespace           = "openshift-dns"

	// OpenShiftUserCriticalPriorityClass is the default priority class for the operands on OpenShift.
	// OpenShift requires platform components to use either a "system-*" or the "openshift-user-critical"
	// priority class. This class does not exist on vanilla Kubernetes, hence it is only set on OpenShift.
	OpenShiftUserCriticalPriorityClass = "openshift-user-critical"
)

var FlowCollectorName = types.NamespacedName{Name: "cluster"}
var EnvNoHTTP2 = corev1.EnvVar{
	Name:  "GODEBUG",
	Value: "http2server=0",
}

type Vendor string

const (
	VendorOpenShift           Vendor = "OpenShift"
	VendorOpenShiftDownstream Vendor = "OpenShift_Downstream"
)
