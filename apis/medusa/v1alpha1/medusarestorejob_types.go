/*
Copyright 2021.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!
// NOTE: json tags are required.  Any new fields you add must have json tags for the fields to be serialized.

// MedusaRestoreJobSpec defines the desired state of MedusaRestoreJob
type MedusaRestoreJobSpec struct {
	// The name of the MedusaBackup to restore. Set exactly one of Backup and TargetTimestamp.
	// +optional
	Backup string `json:"backup,omitempty"`

	// TargetTimestamp is the point in time to restore to, for a PITR restore.
	// Either an RFC3339 timestamp with a required zone (for example 2026-11-03T10:35:11.123Z) or
	// Unix epoch seconds as a decimal string (for example 1721046600.5).
	// Cassandra replays to millisecond precision, finer precision is lost.
	// Set exactly one of TargetTimestamp and Backup. The base backups must have been taken with pitr.enabled=true.
	// +optional
	TargetTimestamp string `json:"targetTimestamp,omitempty"`

	// Name of the Cassandra datacenter to perform the restore on.
	CassandraDatacenter string `json:"cassandraDatacenter"`
}

// MedusaRestoreJobStatus defines the observed state of MedusaRestoreJob
type MedusaRestoreJobStatus struct {
	// A unique key that identifies the restore operation.
	RestoreKey string `json:"restoreKey"`

	RestorePrepared bool `json:"restorePrepared,omitempty"`

	// Mapping between source and target nodes for a restore
	// +optional
	RestoreMapping MedusaRestoreMapping `json:"restoreMapping,omitempty"`

	StartTime metav1.Time `json:"startTime,omitempty"`

	FinishTime metav1.Time `json:"finishTime,omitempty"`

	// DatacenterStopped records when the restore controller first observes the datacenter as stopped.
	// Pods may still be terminating at that point. The PITR stuck-restore notice uses this timestamp.
	DatacenterStopped metav1.Time `json:"datacenterStopped,omitempty"`

	InProgress []string `json:"inProgress,omitempty"`

	Finished []string `json:"finished,omitempty"`

	Failed []string `json:"failed,omitempty"`

	// Message holds the terminal failure reason or a notice when a PITR restore is still waiting
	// for its datacenter to become ready more than 60 minutes after stopping it.
	Message string `json:"message,omitempty"`
}

//+kubebuilder:object:root=true
//+kubebuilder:subresource:status
//+kubebuilder:printcolumn:name="Started",type=date,JSONPath=".status.startTime",description="Restore start time"
//+kubebuilder:printcolumn:name="Finished",type=date,JSONPath=".status.finishTime",description="Restore finish time"
//+kubebuilder:printcolumn:name="Error",type=string,JSONPath=".status.message",description="Error message"

// MedusaRestoreJob is the Schema for the medusarestorejobs API
type MedusaRestoreJob struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   MedusaRestoreJobSpec   `json:"spec,omitempty"`
	Status MedusaRestoreJobStatus `json:"status,omitempty"`
}

type MedusaRestoreMapping struct {
	// Whether the restore is in-place or not
	// +optional
	InPlace *bool `json:"in_place"`

	// Mapping between source and target nodes for a restore
	HostMap map[string]MappingSource `json:"host_map,omitempty"`

	// Pitr holds the PITR data. It is set only for PITR restores.
	// +optional
	Pitr *PitrRestoreBlock `json:"pitr,omitempty"`
}

// PitrRestoreBlock describes a point-in-time restore for the nodes of a datacenter.
type PitrRestoreBlock struct {
	// TargetTimestamp is the value of spec.targetTimestamp, unchanged. Medusa converts it to the format
	// of Cassandra's restore_point_in_time when it renders the replay configuration.
	TargetTimestamp string `json:"target_timestamp"`

	// NodeBackups maps each source node to the name of its selected base backup.
	NodeBackups map[string]string `json:"node_backups"`
}

type MappingSource struct {
	Source []string `json:"source"`
	Seed   bool     `json:"seed"`
}

//+kubebuilder:object:root=true

// MedusaRestoreJobList contains a list of MedusaRestoreJob
type MedusaRestoreJobList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []MedusaRestoreJob `json:"items"`
}
