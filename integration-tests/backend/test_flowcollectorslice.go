package e2etests

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	filePath "path/filepath"

	g "github.com/onsi/ginkgo/v2"
	o "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	e2eoutput "k8s.io/kubernetes/test/e2e/framework/pod/output"
)

var _ = g.Describe("[sig-netobserv] Network_Observability", func() {

	defer g.GinkgoRecover()
	var (
		namespace            string
		flowSliceFixturePath = filePath.Join(baseDir, "flowcollectorSlice_v1alpha1_template.yaml")
	)

	g.BeforeEach(func() {
		oc := NewCLI()
		namespace = oc.Namespace()
	})

	g.It("Author:aramesha-Critical-86388-Verify flowCollectorSlice collectionMode: AlwaysCollect [Serial]", func() {
		// Test ping pods template variables
		pingPodsTemplate := filePath.Join(baseDir, "test-ping-pods_template.yaml")
		testPingPodsTemplate := TestPingPodsTemplate{
			ServerNS:    "test-ping-server-86388-always",
			ClientNS:    "test-ping-client-86388-always",
			PingTargets: "192.168.1.0 8.8.8.8",
			Template:    pingPodsTemplate,
		}

		subnetLabelsConfig := []map[string]interface{}{
			{
				"name": "external-api",
				"cidrs": []string{
					"8.8.8.8/32",
					"1.1.1.1/32",
				},
			},
			{
				"name": "internal-service",
				"cidrs": []string{
					"192.168.1.0/24",
				},
			},
		}

		config, err := json.Marshal(subnetLabelsConfig)
		o.Expect(err).ToNot(o.HaveOccurred())
		subnetLabels := string(config)

		g.By("Deploy FlowCollectorSlice")
		startTime := time.Now()
		defer deleteNamespace(testPingPodsTemplate.ClientNS)
		err = createNamespace(testPingPodsTemplate.ClientNS)
		o.Expect(err).NotTo(o.HaveOccurred())
		flowSlice := FlowcollectorSlice{
			Name:         "subnet-label-slice",
			Namespace:    testPingPodsTemplate.ClientNS,
			SubnetLabels: subnetLabels,
			Template:     flowSliceFixturePath,
		}

		defer func() { _ = flowSlice.DeleteFlowcollectorSlice() }()
		flowSlice.CreateFlowcollectorSlice()

		g.By("Deploy FlowCollector with SlicesEnabled in AlwaysCollect mode")
		flow := Flowcollector{
			Namespace:         namespace,
			MonolithicLokiURL: fmt.Sprintf("http://loki.%s.svc:3100/", namespace),
			CollectionMode:    "AlwaysCollect",
			SlicesEnable:      "true",
			Template:          flowFixturePath,
		}

		defer func() { _ = flow.DeleteFlowcollector() }()
		flow.CreateFlowcollector()
		flowSlice.WaitForFlowcollectorSliceReady()

		g.By("Deploy test ping server and client pods")
		defer deleteNamespace(testPingPodsTemplate.ServerNS)
		err = testPingPodsTemplate.createPingPods()
		o.Expect(err).NotTo(o.HaveOccurred())
		assertAllPodsToBeReady(testPingPodsTemplate.ServerNS)
		assertAllPodsToBeReady(testPingPodsTemplate.ClientNS)

		g.By("Wait for a min before logs gets collected and written to loki")
		time.Sleep(60 * time.Second)

		// Scenario1: Internal IP subnetLabel
		g.By("Verify flows with internal-service subnetLabel")
		lokilabels := Lokilabels{
			App:             "netobserv-flowcollector",
			SrcK8SNamespace: testPingPodsTemplate.ClientNS,
		}
		parameters := []string{"DstAddr=\"192.168.1.0\""}

		flowRecords, err := lokilabels.GetMonolithicLokiFlowLogs(flow.MonolithicLokiURL, startTime, parameters...)
		o.Expect(err).NotTo(o.HaveOccurred())
		o.Expect(len(flowRecords)).Should(o.BeNumerically(">", 0), "expected number of flows from client NS to internal-service > 0")
		for _, r := range flowRecords {
			o.Expect(r.Flowlog.DstSubnetLabel).Should(o.ContainSubstring("internal-service"))
		}

		// Scenario2: External IP subnetLabel
		g.By("Verify flows with external-api subnetLabel")
		parameters = []string{"DstAddr=\"8.8.8.8\""}

		flowRecords, err = lokilabels.GetMonolithicLokiFlowLogs(flow.MonolithicLokiURL, startTime, parameters...)
		o.Expect(err).NotTo(o.HaveOccurred())
		o.Expect(len(flowRecords)).Should(o.BeNumerically(">", 0), "expected number of flows from client NS to external-api > 0")
		for _, r := range flowRecords {
			o.Expect(r.Flowlog.DstSubnetLabel).Should(o.ContainSubstring("external-api"))
		}

		// Scenario3: Flows are collected from namespaces without Slice deployed too
		g.By("Verify flows having no subnet label")
		lokilabels = Lokilabels{
			App:             "netobserv-flowcollector",
			SrcK8SNamespace: testPingPodsTemplate.ServerNS,
		}

		flowRecords, err = lokilabels.GetMonolithicLokiFlowLogs(flow.MonolithicLokiURL, startTime, parameters...)
		o.Expect(err).NotTo(o.HaveOccurred())
		o.Expect(len(flowRecords)).Should(o.BeNumerically(">", 0), "expected number of flows from server NS > 0")
		for _, r := range flowRecords {
			o.Expect(r.Flowlog.DstSubnetLabel).Should(o.ContainSubstring("external-api"))
		}
	})

	g.It("Author:aramesha-Critical-86388-Verify flowCollectorSlice collectionMode: AllowList [Serial]", func() {
		// Test ping pods template variables
		pingPodsTemplate := filePath.Join(baseDir, "test-ping-pods_template.yaml")
		testPingPodsTemplate := TestPingPodsTemplate{
			ServerNS:    "test-ping-server-86388-allowlist",
			ClientNS:    "test-ping-client-86388-allowlist",
			PingTargets: "8.8.8.8",
			Template:    pingPodsTemplate,
		}

		g.By("Deploy FlowCollectorSlice")
		startTime := time.Now()
		defer deleteNamespace(testPingPodsTemplate.ClientNS)
		err := createNamespace(testPingPodsTemplate.ClientNS)
		o.Expect(err).NotTo(o.HaveOccurred())
		flowSlice := FlowcollectorSlice{
			Name:      "namespace-slice",
			Namespace: testPingPodsTemplate.ClientNS,
			Sampling:  "3",
			Template:  flowSliceFixturePath,
		}

		defer func() { _ = flowSlice.DeleteFlowcollectorSlice() }()
		flowSlice.CreateFlowcollectorSlice()

		g.By("Deploy FlowCollector with Slices enabled in AllowList mode")
		flow := Flowcollector{
			Namespace:         namespace,
			MonolithicLokiURL: fmt.Sprintf("http://loki.%s.svc:3100/", namespace),
			CollectionMode:    "AllowList",
			SlicesEnable:      "true",
			NamespacesAllow:   []string{"\"/openshift-.*/\""},
			Template:          flowFixturePath,
		}

		defer func() { _ = flow.DeleteFlowcollector() }()
		flow.CreateFlowcollector()
		flowSlice.WaitForFlowcollectorSliceReady()

		g.By("Deploy test ping server and client pods")
		defer deleteNamespace(testPingPodsTemplate.ServerNS)
		err = testPingPodsTemplate.createPingPods()
		o.Expect(err).NotTo(o.HaveOccurred())
		assertAllPodsToBeReady(testPingPodsTemplate.ServerNS)
		assertAllPodsToBeReady(testPingPodsTemplate.ClientNS)

		g.By("Wait for a min before logs gets collected and written to loki")
		time.Sleep(60 * time.Second)

		// Scenario1: Ping from namespace where flowCollectorSlice is deployed
		g.By("Verify flows from client NS")
		lokilabels := Lokilabels{
			App:             "netobserv-flowcollector",
			SrcK8SNamespace: testPingPodsTemplate.ClientNS,
		}
		parameters := []string{"DstAddr=\"8.8.8.8\""}

		flowRecords, err := lokilabels.GetMonolithicLokiFlowLogs(flow.MonolithicLokiURL, startTime, parameters...)
		o.Expect(err).NotTo(o.HaveOccurred())
		o.Expect(len(flowRecords)).Should(o.BeNumerically(">", 0), "expected number of flows from client NS > 0")
		for _, r := range flowRecords {
			o.Expect(r.Flowlog.Sampling).Should(o.BeNumerically("==", 3))
		}

		// Scenario2: Ping from namespace where flowCollectorSlice is NOT deployed
		g.By("Verify NO flows are seen from server NS")
		lokilabels = Lokilabels{
			App:             "netobserv-flowcollector",
			SrcK8SNamespace: testPingPodsTemplate.ServerNS,
			AllowEmpty:      true,
		}

		flowRecords, err = lokilabels.GetMonolithicLokiFlowLogs(flow.MonolithicLokiURL, startTime, parameters...)
		o.Expect(err).NotTo(o.HaveOccurred())
		o.Expect(len(flowRecords)).Should(o.BeNumerically("==", 0), "expected number of flows from server NS = 0")

		// Scenario3: Flows from namespace in allowedNamespaces section of flowcollector
		g.By("Verify flows are seen to openshift-dns")
		lokilabels = Lokilabels{
			App:             "netobserv-flowcollector",
			SrcK8SNamespace: "openshift-dns",
		}

		flowRecords, err = lokilabels.GetMonolithicLokiFlowLogs(flow.MonolithicLokiURL, startTime)
		o.Expect(err).NotTo(o.HaveOccurred())
		o.Expect(len(flowRecords)).Should(o.BeNumerically(">", 0), "expected number of flows from openshift-dns NS > 0")

		// Scenario4: Flows between namespaces with one in allowedNamespaces section should still be collected
		g.By("Verify flows between namespaces")
		startTime = time.Now()
		// Get server pod IP
		ipStackType := checkIPStackType()
		serverPodIP, _ := getPodIP(testPingPodsTemplate.ServerNS, "ping-server", ipStackType)

		_, err = e2eoutput.RunHostCmd(testPingPodsTemplate.ClientNS, "ping-client", "ping -w 120 "+serverPodIP)
		o.Expect(err).NotTo(o.HaveOccurred())
		time.Sleep(60 * time.Second)

		lokilabels = Lokilabels{
			App:             "netobserv-flowcollector",
			SrcK8SNamespace: testPingPodsTemplate.ClientNS,
			DstK8SNamespace: testPingPodsTemplate.ServerNS,
		}

		flowRecords, err = lokilabels.GetMonolithicLokiFlowLogs(flow.MonolithicLokiURL, startTime)
		o.Expect(err).NotTo(o.HaveOccurred())
		o.Expect(len(flowRecords)).Should(o.BeNumerically(">", 0), "expected number of flows between test namespaces > 0")
	})

	g.It("Verify capped FlowCollectorSlices are reflected in dynamic FLP config [Serial]", func() {
		ctx := context.Background()
		hasSchemaField := func(crdName string, path []string) bool {
			crd, err := getDynamicResource("crd", crdName, "")
			if err != nil {
				return false
			}
			versions, found, err := unstructured.NestedSlice(crd.Object, "spec", "versions")
			if err != nil || !found {
				return false
			}
			for _, rawVersion := range versions {
				version, ok := rawVersion.(map[string]interface{})
				if !ok || version["served"] != true {
					continue
				}
				schema, found, err := unstructured.NestedMap(version, "schema", "openAPIV3Schema")
				if err != nil || !found {
					continue
				}
				field, found, err := unstructured.NestedFieldNoCopy(schema, path...)
				if err == nil && found {
					if _, ok := field.(map[string]interface{}); ok {
						return true
					}
				}
			}
			return false
		}
		if !hasSchemaField("flowcollectors.flows.netobserv.io",
			[]string{"properties", "spec", "properties", "processor", "properties", "slicesConfig", "properties", "maxSlicesPerNamespace"}) {
			g.Skip("deployed FlowCollector CRD does not include maxSlicesPerNamespace")
		}

		otherNamespace := "slice-cap-tenant-" + getRandomString()
		o.Expect(createNamespace(otherNamespace)).ToNot(o.HaveOccurred())
		defer deleteNamespace(otherNamespace)

		sliceGVR, err := resolveGVR("flowcollectorslice")
		o.Expect(err).ToNot(o.HaveOccurred())
		flowCollectorGVR, err := resolveGVR("flowcollector")
		o.Expect(err).ToNot(o.HaveOccurred())

		createSlice := func(ns, name, label, cidr string) error {
			obj := &unstructured.Unstructured{Object: map[string]interface{}{
				"apiVersion": "flows.netobserv.io/v1alpha1",
				"kind":       "FlowCollectorSlice",
				"metadata":   map[string]interface{}{"name": name, "namespace": ns},
				"spec": map[string]interface{}{"subnetLabels": []interface{}{
					map[string]interface{}{"name": label, "cidrs": []interface{}{cidr}},
				}},
			}}
			_, err := k8sDynClient.Resource(sliceGVR).Namespace(ns).Create(ctx, obj, metav1.CreateOptions{})
			return err
		}
		patchCap := func(maxSlices int) error {
			patch, err := json.Marshal(map[string]interface{}{"spec": map[string]interface{}{
				"processor": map[string]interface{}{"slicesConfig": map[string]interface{}{"maxSlicesPerNamespace": maxSlices}},
			}})
			if err != nil {
				return err
			}
			_, err = k8sDynClient.Resource(flowCollectorGVR).Patch(ctx, "cluster", types.MergePatchType, patch, metav1.PatchOptions{})
			return err
		}
		waitForDynamicConfig := func(required, absent []string) {
			err := wait.PollUntilContextTimeout(ctx, 5*time.Second, 180*time.Second, true, func(ctx context.Context) (bool, error) {
				cm, err := k8sDynClient.Resource(gvrMap["cm"]).Namespace(namespace).Get(ctx, "flowlogs-pipeline-config-dynamic", metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return false, nil
				}
				if err != nil {
					return false, err
				}
				config, found, err := unstructured.NestedString(cm.Object, "data", "config.yaml")
				if err != nil || !found {
					return false, err
				}
				for _, value := range required {
					if !strings.Contains(config, value) {
						return false, nil
					}
				}
				for _, value := range absent {
					if strings.Contains(config, value) {
						return false, nil
					}
				}
				return true, nil
			})
			o.Expect(err).ToNot(o.HaveOccurred(), "dynamic FLP config did not converge; required=%v absent=%v", required, absent)
		}

		g.By("Creating three slices in one namespace and one in another")
		for i := 1; i <= 3; i++ {
			err = createSlice(namespace, fmt.Sprintf("cap-slice-%02d", i), fmt.Sprintf("cap-label-%02d", i), fmt.Sprintf("192.0.2.%d/32", i))
			o.Expect(err).ToNot(o.HaveOccurred())
		}
		err = createSlice(otherNamespace, "tenant-b-slice", "tenant-b-label", "198.51.100.1/32")
		o.Expect(err).ToNot(o.HaveOccurred())

		flow := Flowcollector{
			Namespace:      namespace,
			LokiEnable:     "false",
			CollectionMode: "AllowList",
			SlicesEnable:   "true",
			Template:       flowFixturePath,
		}
		defer func() { _ = flow.DeleteFlowcollector() }()
		flow.CreateFlowcollector()

		g.By("Checking the generated config excludes the slice over the cap but includes the other namespace")
		o.Expect(patchCap(2)).ToNot(o.HaveOccurred())
		waitForDynamicConfig(
			[]string{"cap-label-01", "cap-label-02", "tenant-b-label"},
			[]string{"cap-label-03"},
		)

		g.By("Checking the generated config includes the slice after raising the cap")
		o.Expect(patchCap(3)).ToNot(o.HaveOccurred())
		waitForDynamicConfig([]string{"cap-label-01", "cap-label-02", "cap-label-03", "tenant-b-label"}, nil)
	})
})
