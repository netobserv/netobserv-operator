//nolint:revive,staticcheck
package envtest

import (
	"context"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	flowslatest "github.com/netobserv/netobserv-operator/api/flowcollector/v1beta2"
	sliceslatest "github.com/netobserv/netobserv-operator/api/flowcollectorslice/v1alpha1"
	"github.com/netobserv/netobserv-operator/internal/controller/flp/slicesstatus"
	"github.com/netobserv/netobserv-operator/internal/pkg/test"
)

// ControllerSlicesSpecs verifies the FlowCollectorSlices handling: per-namespace capping via
// maxSlicesPerNamespace, and the status reporting (FilterApplied, SubnetLabelsConfigured, Ready
// condition) of accepted and ignored slices. In particular, it checks that status fields are
// correctly persisted for the accepted, capped slices.
func ControllerSlicesSpecs(ctxGetter test.ContextGetter) {
	var ctx context.Context
	var k8sClient client.Client
	BeforeEach(func() {
		ctx, k8sClient = ctxGetter()
	})

	const operatorNamespace = "main-namespace"
	const tenantNamespace = "slice-tenant"
	const otherTenantNamespace = "other-namespace"
	const maxTwoMsg = "Slice ignored: maximum number of slices per namespace is reached (max=2)"
	crKey := types.NamespacedName{Name: "cluster"}

	// 3 slices in tenantNamespace (one over the cap of two), 1 slice in another namespace
	sliceA1 := sliceslatest.FlowCollectorSlice{
		ObjectMeta: metav1.ObjectMeta{Name: "slice-a1", Namespace: tenantNamespace},
		Spec: sliceslatest.FlowCollectorSliceSpec{
			SubnetLabels: []sliceslatest.SubnetLabel{
				{Name: "ext-svc", CIDRs: []string{"1.2.3.4/32"}},
			},
		},
	}
	sliceA2 := sliceslatest.FlowCollectorSlice{
		ObjectMeta: metav1.ObjectMeta{Name: "slice-a2", Namespace: tenantNamespace},
	}
	sliceA3 := sliceslatest.FlowCollectorSlice{
		ObjectMeta: metav1.ObjectMeta{Name: "slice-a3", Namespace: tenantNamespace},
	}
	sliceB1 := sliceslatest.FlowCollectorSlice{
		ObjectMeta: metav1.ObjectMeta{Name: "slice-b1", Namespace: otherTenantNamespace},
	}
	allSlices := []*sliceslatest.FlowCollectorSlice{&sliceA1, &sliceA2, &sliceA3, &sliceB1}

	Context("Deploying FLP with FlowCollectorSlices enabled", func() {
		It("Should create and report status", func() {
			created := &flowslatest.FlowCollector{
				ObjectMeta: metav1.ObjectMeta{Name: crKey.Name},
				Spec: flowslatest.FlowCollectorSpec{
					Namespace:       operatorNamespace,
					DeploymentModel: flowslatest.DeploymentModelDirect,
					Processor: flowslatest.FlowCollectorFLP{
						SlicesConfig: &flowslatest.SlicesConfig{
							Enable:                true,
							MaxSlicesPerNamespace: ptr.To(int32(2)),
							CollectionMode:        flowslatest.CollectionAllowList,
						},
					},
				},
			}
			Eventually(func() error {
				return k8sClient.Create(ctx, created)
			}, timeout, interval).Should(Succeed())

			for _, slice := range allSlices {
				Eventually(func() error {
					return k8sClient.Create(ctx, slice)
				}, timeout, interval).Should(Succeed())
			}

			By("Expecting the first slice to have its filter and subnet label configured")
			Eventually(func(g Gomega) {
				slice := sliceslatest.FlowCollectorSlice{}
				g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: sliceA1.Name, Namespace: tenantNamespace}, &slice)).To(Succeed())
				g.Expect(slice.Status.FilterApplied).To(Equal(fmt.Sprintf(`SrcK8S_Namespace=%q or DstK8S_Namespace=%q`, tenantNamespace, tenantNamespace)))
				g.Expect(slice.Status.SubnetLabelsConfigured).To(Equal(1))
				cond := meta.FindStatusCondition(slice.Status.Conditions, slicesstatus.ConditionReady)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			}, timeout, interval).Should(Succeed())

			By("Expecting the second slice to be deduplicated against the first one")
			Eventually(func(g Gomega) {
				slice := sliceslatest.FlowCollectorSlice{}
				g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: sliceA2.Name, Namespace: tenantNamespace}, &slice)).To(Succeed())
				g.Expect(slice.Status.FilterApplied).To(Equal(`(skipped, not needed)`))
				g.Expect(slice.Status.SubnetLabelsConfigured).To(Equal(0))
				cond := meta.FindStatusCondition(slice.Status.Conditions, slicesstatus.ConditionReady)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			}, timeout, interval).Should(Succeed())

			By("Expecting the third slice to be ignored as it exceeds the per-namespace cap")
			Eventually(func(g Gomega) {
				slice := sliceslatest.FlowCollectorSlice{}
				g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: sliceA3.Name, Namespace: tenantNamespace}, &slice)).To(Succeed())
				g.Expect(slice.Status.FilterApplied).To(Equal(""))
				g.Expect(slice.Status.SubnetLabelsConfigured).To(Equal(0))
				cond := meta.FindStatusCondition(slice.Status.Conditions, slicesstatus.ConditionReady)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Message).To(Equal(maxTwoMsg))
			}, timeout, interval).Should(Succeed())

			By("Expecting the slice of another namespace to be accepted")
			Eventually(func(g Gomega) {
				slice := sliceslatest.FlowCollectorSlice{}
				g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: sliceB1.Name, Namespace: otherTenantNamespace}, &slice)).To(Succeed())
				g.Expect(slice.Status.FilterApplied).To(Equal(fmt.Sprintf(`SrcK8S_Namespace=%q or DstK8S_Namespace=%q`, otherTenantNamespace, otherTenantNamespace)))
				cond := meta.FindStatusCondition(slice.Status.Conditions, slicesstatus.ConditionReady)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			}, timeout, interval).Should(Succeed())
		})

		It("Should accept the third slice when the administrator raises the cap", func() {
			test.UpdateCR(ctx, k8sClient, crKey, func(fc *flowslatest.FlowCollector) {
				fc.Spec.Processor.SlicesConfig.MaxSlicesPerNamespace = ptr.To(int32(3))
			})

			By("Expecting the third slice to be accepted and its failure condition cleared")
			Eventually(func(g Gomega) {
				slice := sliceslatest.FlowCollectorSlice{}
				g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: sliceA3.Name, Namespace: tenantNamespace}, &slice)).To(Succeed())
				g.Expect(slice.Status.FilterApplied).To(Equal(`(skipped, not needed)`))
				cond := meta.FindStatusCondition(slice.Status.Conditions, slicesstatus.ConditionReady)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			}, timeout, interval).Should(Succeed())
		})

		It("Should cleanup", func() {
			for _, slice := range allSlices {
				s := sliceslatest.FlowCollectorSlice{}
				err := k8sClient.Get(ctx, types.NamespacedName{Name: slice.Name, Namespace: slice.Namespace}, &s)
				if err == nil {
					Expect(k8sClient.Delete(ctx, &s)).Should(Succeed())
				}
			}
			test.CleanupCR(ctx, k8sClient, crKey)
		})
	})
}
