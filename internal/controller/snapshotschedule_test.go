/*
Copyright (C) 2019  The snapscheduler authors

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published
by the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program.  If not, see <https://www.gnu.org/licenses/>.
*/

// nolint funlen  // Long test functions ok
package controller

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	snapv1 "github.com/kubernetes-csi/external-snapshotter/client/v8/apis/volumesnapshot/v1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	v1 "k8s.io/api/core/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/pointer"
	"sigs.k8s.io/controller-runtime/pkg/client"

	snapschedulerv1 "github.com/backube/snapscheduler/api/v1"
)

const (
	timeFormat = time.RFC3339
)

var _ = DescribeTable("Determining the next snapshot time",
	func(cronspec string, current string, next string, expectErr bool) {
		ctime, _ := time.Parse(timeFormat, current)
		got, err := getNextSnapTime(cronspec, ctime)
		if expectErr {
			Expect(err).To(HaveOccurred())
		} else {
			want, _ := time.Parse(timeFormat, next)
			Expect(got).To(Equal(want))
		}
	},
	Entry("@hourly shortcut", "@hourly", "2013-02-01T11:04:05Z", "2013-02-01T12:00:00Z", false),
	Entry("01:02 on July 23 every year", "2 1 23 7 *", "2010-01-01T00:00:00Z", "2010-07-23T01:02:00Z", false),
	Entry("invalid spec", "invalid_spec", "2013-02-01T11:04:05Z", "unused", true),
)

var _ = Describe("newSnapForClaim", func() {
	It("creates a snapshot object based on a pvc, schedule, snapclass", func() {
		pvc := corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "mypvc",
				Namespace: "mynamespace",
			},
		}
		schedule := snapschedulerv1.SnapshotSchedule{}
		schedule.Name = "mysched"
		schedule.UID = "bb327b3e-2e87-4e0a-9b42-12d61c08bf97"
		schedule.Kind = "SnapshotSchedule"
		schedule.APIVersion = "snapscheduler.backube.io/v1"
		snapname := "mysnap"
		snapClass := "snapclass"
		scheduleName := "mysched"
		schedTime, _ := time.Parse(timeFormat, "2010-07-23T01:02:00Z")
		template := snapschedulerv1.SnapshotTemplateSpec{SnapshotClassName: &snapClass}
		snap := newSnapForClaim(snapname, pvc, &schedule, schedTime, &template, false)

		Expect(snap.Name).To(Equal(snapname))
		Expect(snap.Namespace).To(Equal(pvc.Namespace))
		Expect(*snap.Spec.Source.PersistentVolumeClaimName).To(Equal(pvc.Name))
		Expect(snap.Spec.VolumeSnapshotClassName).NotTo(BeNil())
		Expect(*snap.Spec.VolumeSnapshotClassName).To(Equal(snapClass))
		Expect(snap.ObjectMeta.OwnerReferences).To(BeEmpty())
		Expect(snap.Labels).To(HaveKeyWithValue(ScheduleKey, scheduleName))
		Expect(snap.Annotations).To(BeEmpty())
	})
	It("allows providing addl labels and annotations, and checks enableOwnerReferences", func() {
		pvc := corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "mypvc",
				Namespace: "mynamespace",
			},
		}
		schedule := snapschedulerv1.SnapshotSchedule{}
		schedule.Name = "mysched"
		schedule.UID = "bb327b3e-2e87-4e0a-9b42-12d61c08bf97"
		schedule.Kind = "SnapshotSchedule"
		schedule.APIVersion = "snapscheduler.backube.io/v1"
		snapname := "mysnap"
		scheduleName := "mysched"
		schedTime, _ := time.Parse(timeFormat, "2010-07-23T01:02:00Z")
		labels := make(map[string]string, 2)
		labels["one"] = "two"
		labels["three"] = "four"
		annotations := make(map[string]string, 2)
		annotations["five"] = "six"
		annotations["seven"] = "eight"
		template := snapschedulerv1.SnapshotTemplateSpec{Labels: labels, Annotations: annotations}
		snap := newSnapForClaim(snapname, pvc, &schedule, schedTime, &template, true)
		// Some tests depend on knowing the internals :(
		Expect(snap.Spec.VolumeSnapshotClassName).To(BeNil())
		Expect(snap.Labels).NotTo(BeNil())
		Expect(snap.Labels).To(HaveKeyWithValue(ScheduleKey, scheduleName))
		Expect(snap.Labels).To(HaveKeyWithValue(WhenKey, schedTime.Format(timeYYYYMMDDHHMMSS)))
		Expect(snap.Labels).To(HaveKeyWithValue("three", "four"))
		Expect(snap.Labels).NotTo(HaveKey("five"))
		Expect(snap.Annotations).To(HaveKeyWithValue("five", "six"))
		Expect(snap.Annotations).To(HaveKeyWithValue("seven", "eight"))
		Expect(snap.Annotations).NotTo(HaveKey(ScheduleKey))
		Expect(snap.Annotations).NotTo(HaveKey("three"))
		Expect(snap.Annotations).To(HaveLen(2))
		// Test for ownerReferences
		Expect(snap.OwnerReferences).To(HaveLen(1))
		ownerRef := snap.OwnerReferences[0]
		Expect(ownerRef.APIVersion).To(Equal(schedule.APIVersion))
		Expect(ownerRef.Kind).To(Equal(schedule.Kind))
		Expect(ownerRef.Name).To(Equal(schedule.Name))
		Expect(ownerRef.UID).To(Equal(schedule.UID))
		Expect(len(snap.Labels)).To(Equal(4))
	})
	It("tolerates a nil snapshot template", func() {
		pvc := corev1.PersistentVolumeClaim{}
		schedule := snapschedulerv1.SnapshotSchedule{}
		schedule.Name = "mysched"
		schedTime, _ := time.Parse(timeFormat, "2010-07-23T01:02:00Z")
		snap := newSnapForClaim("mysnap", pvc, &schedule, schedTime, nil, false)

		Expect(snap.Spec.VolumeSnapshotClassName).To(BeNil())
		Expect(snap.Labels).To(HaveLen(2))
		Expect(snap.Labels).To(HaveKeyWithValue(ScheduleKey, schedule.Name))
		Expect(snap.Labels).To(HaveKeyWithValue(WhenKey, schedTime.Format(timeYYYYMMDDHHMMSS)))
		Expect(snap.Annotations).To(BeNil())
	})
})

var _ = Describe("UpdateNextSnapTime", func() {
	It("A nil schedule should generate an error", func() {
		Expect(updateNextSnapTime(nil, time.Now())).NotTo(Succeed())
	})
	It("An empty cronspec should generate an error", func() {
		s := &snapschedulerv1.SnapshotSchedule{}
		Expect(updateNextSnapTime(s, time.Now())).NotTo(Succeed())
	})
	It("should generate the correct next time", func() {
		s := &snapschedulerv1.SnapshotSchedule{}
		s.Spec.Schedule = "2 1 23 7 *"
		cTime, _ := time.Parse(timeFormat, "2010-01-01T00:00:00Z")
		Expect(updateNextSnapTime(s, cTime)).To(Succeed())
		expected, _ := time.Parse(timeFormat, "2010-07-23T01:02:00Z")
		Expect(s.Status.NextSnapshotTime.Time).To(Equal(expected))
	})
})

var _ = DescribeTable("Snapshot name generation",
	func(pvcName string, schedName string) {
		// https://github.com/kubernetes/community/blob/master/contributors/design-proposals/architecture/identifiers.md
		const maxAllowedNameLength = 253

		sName := snapshotName(pvcName, schedName, time.Now())
		Expect(len(sName)).To(BeNumerically("<=", maxAllowedNameLength))

		plen := len(pvcName)
		if plen > 10 {
			plen = 10
		}
		Expect(sName).To(ContainSubstring(pvcName[0:plen]))

		slen := len(schedName)
		if slen > 10 {
			slen = 10
		}
		Expect(sName).To(ContainSubstring(schedName[0:slen]))
	},
	Entry("both names are short", "foo", "bar"),
	Entry("PVC name is long", strings.Repeat("x", 250), "blah"),
	Entry("Schedule name is long", "blah", strings.Repeat("y", 250)),
	Entry("both names are long", strings.Repeat("x", 250), strings.Repeat("y", 250)),
)

func TestSnapshotName(t *testing.T) {
	data := []struct {
		pvcName   string
		schedName string
	}{
		// both are "short"
		{"foo", "bar"},
		// PVC name is long
		{strings.Repeat("x", 250), "blah"},
		// schedule name is long
		{"blah", strings.Repeat("y", 250)},
		// both are long
		{strings.Repeat("x", 250), strings.Repeat("y", 250)},
	}

	// https://github.com/kubernetes/community/blob/master/contributors/design-proposals/architecture/identifiers.md
	maxAllowedNameLength := 253

	for _, d := range data {
		sName := snapshotName(d.pvcName, d.schedName, time.Now())
		if len(sName) > maxAllowedNameLength {
			t.Errorf("snapshot name is too long. max: %v -- got: %v", maxAllowedNameLength, len(sName))
		}
		plen := len(d.pvcName)
		if plen > 10 {
			plen = 10
		}
		if !strings.Contains(sName, d.pvcName[0:plen]) {
			t.Errorf("Unable to find pvcName in snapshot name. snapshotName: %v -- pvcName: %v", sName, d.pvcName)
		}
		slen := len(d.schedName)
		if slen > 10 {
			slen = 10
		}
		if !strings.Contains(sName, d.schedName[0:slen]) {
			t.Errorf("Unable to find schedName in snapshot name. snapshotName: %v -- schedName: %v", sName, d.schedName)
		}
	}
}

var _ = Describe("Listing PVCs by selector", func() {
	var objects []corev1.PersistentVolumeClaim
	var ns *v1.Namespace
	BeforeEach(func() {
		ns = &v1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "test-",
			},
		}
		Expect(k8sClient.Create(context.TODO(), ns)).To(Succeed())
		Expect(ns.Name).NotTo(BeEmpty())

		objects = []corev1.PersistentVolumeClaim{
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "name-foo",
					Namespace: ns.Name,
					Labels: map[string]string{
						"mylabel": "foo",
					},
				},
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{
						corev1.ReadWriteOnce,
					},
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{
							"storage": resource.MustParse("1Gi"),
						},
					},
				},
			},
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "name-bar",
					Namespace: ns.Name,
					Labels: map[string]string{
						"mylabel": "bar",
					},
				},
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{
						corev1.ReadWriteOnce,
					},
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{
							"storage": resource.MustParse("1Gi"),
						},
					},
				},
			},
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "name-whatever",
					Namespace: ns.Name,
					Labels: map[string]string{
						"some": "label",
						"or":   "another",
					},
				},
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{
						corev1.ReadWriteOnce,
					},
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{
							"storage": resource.MustParse("1Gi"),
						},
					},
				},
			},
		}
	})
	AfterEach(func() {
		Expect(k8sClient.Delete(context.TODO(), ns)).To(Succeed())
	})
	JustBeforeEach(func() {
		for _, o := range objects {
			Expect(k8sClient.Create(context.TODO(), &o)).To(Succeed())
			obj := corev1.PersistentVolumeClaim{}
			Eventually(func() error {
				return k8sClient.Get(context.TODO(), client.ObjectKeyFromObject(&o), &obj)
			}).Should(Succeed())
		}
	})
	It("can find PVCs by label selector", func() {
		mlFoo := &metav1.LabelSelector{
			MatchLabels: map[string]string{
				"mylabel": "foo",
			},
		}
		pvcList, err := listPVCsMatchingSelector(context.TODO(), logger, k8sClient, ns.Name, mlFoo)
		Expect(err).NotTo(HaveOccurred())
		Expect(len(pvcList.Items)).To(Equal(1))
		Expect(pvcList.Items[0].Name).To(Equal("name-foo"))
	})
	It("can find PVCs by match expression", func() {
		meBar := &metav1.LabelSelector{
			MatchExpressions: []metav1.LabelSelectorRequirement{
				{
					Key:      "mylabel",
					Operator: metav1.LabelSelectorOpIn,
					Values: []string{
						"bar",
					},
				},
			},
		}
		pvcList, err := listPVCsMatchingSelector(context.TODO(), logger, k8sClient, ns.Name, meBar)
		Expect(err).NotTo(HaveOccurred())
		Expect(len(pvcList.Items)).To(Equal(1))
		Expect(pvcList.Items[0].Name).To(Equal("name-bar"))
	})
	It("returns everything w/ an empty selector", func() {
		pvcList, err := listPVCsMatchingSelector(context.TODO(), logger, k8sClient, ns.Name, &metav1.LabelSelector{})
		Expect(err).NotTo(HaveOccurred())
		Expect(len(pvcList.Items)).To(Equal(len(objects)))
	})
})

var _ = Describe("Count-based expiration during reconcile", func() {
	var ns *v1.Namespace
	var pvc *corev1.PersistentVolumeClaim
	var ready []snapv1.VolumeSnapshot
	const scheduleName = "schedule"
	BeforeEach(func() {
		ns = &v1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "test-",
			},
		}
		Expect(k8sClient.Create(context.TODO(), ns)).To(Succeed())
		Expect(ns.Name).NotTo(BeEmpty())

		pvc = &corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "pvc1",
				Namespace: ns.Name,
				Labels: map[string]string{
					"mylabel": "foo",
				},
			},
			Spec: corev1.PersistentVolumeClaimSpec{
				AccessModes: []corev1.PersistentVolumeAccessMode{
					corev1.ReadWriteOnce,
				},
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{
						"storage": resource.MustParse("1Gi"),
					},
				},
			},
		}
		Expect(k8sClient.Create(context.TODO(), pvc)).To(Succeed())
		Eventually(func() error {
			return k8sClient.Get(context.TODO(), client.ObjectKeyFromObject(pvc), &corev1.PersistentVolumeClaim{})
		}, timeout, interval).Should(Succeed())

		// The PVC already has maxCount ready snapshots from this schedule
		ready = nil
		for i := 0; i < 3; i++ {
			snap := snapv1.VolumeSnapshot{
				ObjectMeta: metav1.ObjectMeta{
					Name:      fmt.Sprintf("ready-%d", i),
					Namespace: ns.Name,
					Labels: map[string]string{
						ScheduleKey: scheduleName,
					},
				},
				Spec: snapv1.VolumeSnapshotSpec{
					Source: snapv1.VolumeSnapshotSource{
						PersistentVolumeClaimName: &pvc.Name,
					},
				},
			}
			Expect(k8sClient.Create(context.TODO(), &snap)).To(Succeed())
			Eventually(func() error {
				return k8sClient.Get(context.TODO(), client.ObjectKeyFromObject(&snap), &snapv1.VolumeSnapshot{})
			}, timeout, interval).Should(Succeed())
			snap.Status = &snapv1.VolumeSnapshotStatus{ReadyToUse: pointer.Bool(true)}
			Expect(k8sClient.Status().Update(context.TODO(), &snap)).To(Succeed())
			Eventually(func() bool {
				s := &snapv1.VolumeSnapshot{}
				Expect(k8sClient.Get(context.TODO(), client.ObjectKeyFromObject(&snap), s)).To(Succeed())
				return isSnapshotReady(s)
			}, timeout, interval).Should(BeTrue())
			ready = append(ready, snap)
			// Distinct creation timestamps (second resolution)
			time.Sleep(time.Second)
		}
	})
	AfterEach(func() {
		Expect(k8sClient.Delete(context.TODO(), ns)).To(Succeed())
	})
	It("keeps the snapshot it just created when the PVC is at maxCount", func() {
		maxCount := int32(3)
		schedule := &snapschedulerv1.SnapshotSchedule{
			ObjectMeta: metav1.ObjectMeta{
				Name:      scheduleName,
				Namespace: ns.Name,
			},
			Spec: snapschedulerv1.SnapshotScheduleSpec{
				Schedule: "@hourly",
				ClaimSelector: metav1.LabelSelector{
					MatchLabels: map[string]string{"mylabel": "foo"},
				},
				Retention: snapschedulerv1.SnapshotRetentionSpec{
					MaxCount: &maxCount,
				},
			},
		}
		// The scheduled time has passed, so the first pass creates a snapshot
		due := metav1.NewTime(time.Now().Add(-time.Minute))
		schedule.Status.NextSnapshotTime = &due
		tracker := &scheduleTracker{
			readyUIDs: make(map[types.UID]struct{}),
			prevPVCs:  make(map[string]struct{}),
		}

		_, err := doReconcile(context.TODO(), schedule, logger, k8sClient, false, tracker)
		Expect(err).NotTo(HaveOccurred())
		newKey := types.NamespacedName{
			Name:      snapshotName(pvc.Name, schedule.Name, due.UTC()),
			Namespace: ns.Name,
		}
		newSnap := &snapv1.VolumeSnapshot{}
		Eventually(func() error {
			return k8sClient.Get(context.TODO(), newKey, newSnap)
		}, timeout, interval).Should(Succeed())
		Expect(isSnapshotReady(newSnap)).To(BeFalse())
		Expect(schedule.Status.NextSnapshotTime.Time.After(time.Now())).To(BeTrue())

		// The status update triggers a follow-up pass, which runs expiration
		// while the new snapshot is still pending
		_, err = doReconcile(context.TODO(), schedule, logger, k8sClient, false, tracker)
		Expect(err).NotTo(HaveOccurred())

		// The oldest ready snapshot is removed; the pending one is kept
		Eventually(func() bool {
			err := k8sClient.Get(context.TODO(), client.ObjectKeyFromObject(&ready[0]), &snapv1.VolumeSnapshot{})
			return kerrors.IsNotFound(err)
		}, timeout, interval).Should(BeTrue())
		Expect(k8sClient.Get(context.TODO(), newKey, newSnap)).To(Succeed())
		for i := 1; i < len(ready); i++ {
			Expect(k8sClient.Get(context.TODO(), client.ObjectKeyFromObject(&ready[i]), &snapv1.VolumeSnapshot{})).To(Succeed())
		}
	})
})

var _ = Describe("Reconciling a disabled schedule", func() {
	var schedule *snapschedulerv1.SnapshotSchedule
	var tracker *scheduleTracker
	BeforeEach(func() {
		ns := &v1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "test-",
			},
		}
		Expect(k8sClient.Create(context.TODO(), ns)).To(Succeed())

		next := metav1.NewTime(time.Now().Add(time.Hour))
		schedule = &snapschedulerv1.SnapshotSchedule{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "schedule",
				Namespace: ns.Name,
			},
			Spec: snapschedulerv1.SnapshotScheduleSpec{
				Schedule: "@hourly",
				Disabled: true,
			},
			Status: snapschedulerv1.SnapshotScheduleStatus{
				NextSnapshotTime: &next,
			},
		}
		tracker = &scheduleTracker{
			readyUIDs: make(map[types.UID]struct{}),
			prevPVCs:  make(map[string]struct{}),
		}
	})
	It("clears the next snapshot time until the schedule is enabled again", func() {
		// It stays cleared on later passes
		for i := 0; i < 2; i++ {
			_, err := doReconcile(context.TODO(), schedule, logger, k8sClient, false, tracker)
			Expect(err).NotTo(HaveOccurred())
			Expect(schedule.Status.NextSnapshotTime).To(BeNil())
		}

		schedule.Spec.Disabled = false
		_, err := doReconcile(context.TODO(), schedule, logger, k8sClient, false, tracker)
		Expect(err).NotTo(HaveOccurred())
		Expect(schedule.Status.NextSnapshotTime).NotTo(BeNil())
		Expect(schedule.Status.NextSnapshotTime.Time.After(time.Now())).To(BeTrue())
	})
	It("still reports an invalid cronspec", func() {
		schedule.Spec.Schedule = "invalid_spec"
		_, err := doReconcile(context.TODO(), schedule, logger, k8sClient, false, tracker)
		Expect(err).To(HaveOccurred())
		Expect(schedule.Status.NextSnapshotTime).To(BeNil())
	})
})
