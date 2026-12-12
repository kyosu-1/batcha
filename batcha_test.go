package batcha

import (
	"context"
	"reflect"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/batch"
	batchTypes "github.com/aws/aws-sdk-go-v2/service/batch/types"
)

// remoteDefinition mimics what DescribeJobDefinitions returns: managed fields
// set and empty collections filled in by AWS.
func remoteDefinition() batchTypes.JobDefinition {
	return batchTypes.JobDefinition{
		JobDefinitionArn:           aws.String("arn:aws:batch:ap-northeast-1:123456789012:job-definition/test-job:1"),
		JobDefinitionName:          aws.String("test-job"),
		Revision:                   aws.Int32(1),
		Status:                     aws.String("ACTIVE"),
		ContainerOrchestrationType: batchTypes.OrchestrationTypeEcs,
		Type:                       aws.String("container"),
		PlatformCapabilities:       []batchTypes.PlatformCapability{batchTypes.PlatformCapabilityFargate},
		Parameters:                 map[string]string{},
		Tags:                       map[string]string{},
		ContainerProperties: &batchTypes.ContainerProperties{
			Image:       aws.String("nginx:latest"),
			Command:     []string{"/bin/sh"},
			Environment: []batchTypes.KeyValuePair{},
			MountPoints: []batchTypes.MountPoint{},
			Volumes:     []batchTypes.Volume{},
			ResourceRequirements: []batchTypes.ResourceRequirement{
				{Type: batchTypes.ResourceTypeVcpu, Value: aws.String("0.25")},
				{Type: batchTypes.ResourceTypeMemory, Value: aws.String("512")},
			},
		},
	}
}

func TestInputFromRemote(t *testing.T) {
	input, err := inputFromRemote(remoteDefinition())
	if err != nil {
		t.Fatalf("inputFromRemote failed: %v", err)
	}
	m := toMap(input, nil)

	for _, key := range []string{"JobDefinitionArn", "Revision", "Status", "ContainerOrchestrationType"} {
		if _, ok := m[key]; ok {
			t.Errorf("expected AWS-managed key %q to be dropped", key)
		}
	}
	for _, key := range []string{"JobDefinitionName", "Type", "ContainerProperties", "PlatformCapabilities"} {
		if _, ok := m[key]; !ok {
			t.Errorf("expected %q to remain", key)
		}
	}
}

// A hand-written template that only sets what it needs must compare equal to
// the fully populated definition AWS returns for it.
func TestSparseLocalMatchesRemote(t *testing.T) {
	local, err := inputFromRendered(map[string]any{
		"jobDefinitionName":    "test-job",
		"type":                 "container",
		"platformCapabilities": []any{"FARGATE"},
		"containerProperties": map[string]any{
			"image":   "nginx:latest",
			"command": []any{"/bin/sh"},
			"resourceRequirements": []any{
				map[string]any{"type": "VCPU", "value": "0.25"},
				map[string]any{"type": "MEMORY", "value": "512"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	remote, err := inputFromRemote(remoteDefinition())
	if err != nil {
		t.Fatal(err)
	}

	if l, r := toMap(local, nil), toMap(remote, nil); !reflect.DeepEqual(l, r) {
		t.Errorf("expected no difference\n local: %v\nremote: %v", l, r)
	}

	local.ContainerProperties.Image = aws.String("nginx:1.27")
	if reflect.DeepEqual(toMap(local, nil), toMap(remote, nil)) {
		t.Error("expected a difference after changing the image")
	}
}

// Every user-managed field of a remote definition must exist on the register
// input, otherwise inputFromRemote would silently drop it (guards SDK upgrades).
func TestRemoteFieldsCoveredByInput(t *testing.T) {
	managed := map[string]bool{
		"JobDefinitionArn": true, "Revision": true, "Status": true, "ContainerOrchestrationType": true,
	}
	inputType := reflect.TypeFor[batch.RegisterJobDefinitionInput]()
	remoteType := reflect.TypeFor[batchTypes.JobDefinition]()
	for i := 0; i < remoteType.NumField(); i++ {
		f := remoteType.Field(i)
		if !f.IsExported() || managed[f.Name] {
			continue
		}
		if _, ok := inputType.FieldByName(f.Name); !ok {
			t.Errorf("JobDefinition.%s has no counterpart in RegisterJobDefinitionInput", f.Name)
		}
	}
}

type fakeDescribeClient struct {
	pages [][]batchTypes.JobDefinition
	calls int
}

func (f *fakeDescribeClient) DescribeJobDefinitions(_ context.Context, in *batch.DescribeJobDefinitionsInput, _ ...func(*batch.Options)) (*batch.DescribeJobDefinitionsOutput, error) {
	i := f.calls
	f.calls++
	out := &batch.DescribeJobDefinitionsOutput{}
	if i < len(f.pages) {
		out.JobDefinitions = f.pages[i]
	}
	if i+1 < len(f.pages) {
		out.NextToken = aws.String("next")
	}
	return out, nil
}

func TestFetchLatestActive_ReadsAllPages(t *testing.T) {
	rev := func(n int32) batchTypes.JobDefinition {
		return batchTypes.JobDefinition{JobDefinitionName: aws.String("job"), Revision: aws.Int32(n)}
	}
	client := &fakeDescribeClient{pages: [][]batchTypes.JobDefinition{
		{rev(1), rev(3)},
		{rev(7), rev(2)}, // the latest revision is on the second page
		{rev(5)},
	}}

	latest, count, err := fetchLatestActive(context.Background(), client, "job")
	if err != nil {
		t.Fatal(err)
	}
	if latest == nil || aws.ToInt32(latest.Revision) != 7 {
		t.Errorf("latest = %+v, want revision 7", latest)
	}
	if count != 5 {
		t.Errorf("count = %d, want 5", count)
	}
}

func TestFetchLatestActive_None(t *testing.T) {
	latest, count, err := fetchLatestActive(context.Background(), &fakeDescribeClient{}, "job")
	if err != nil {
		t.Fatal(err)
	}
	if latest != nil || count != 0 {
		t.Errorf("got %+v, %d; want nil, 0", latest, count)
	}
}
