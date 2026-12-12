package batcha

import (
	"reflect"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/batch"
	batchTypes "github.com/aws/aws-sdk-go-v2/service/batch/types"
)

func TestToCamelCase(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"", ""},
		{"A", "a"},
		{"JobDefinitionName", "jobDefinitionName"},
		{"Type", "type"},
		{"ContainerProperties", "containerProperties"},
		{"VCPU", "vCPU"},
		{"already", "already"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := toCamelCase(tt.input)
			if got != tt.want {
				t.Errorf("toCamelCase(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func eksInput() *batch.RegisterJobDefinitionInput {
	return &batch.RegisterJobDefinitionInput{
		JobDefinitionName: aws.String("eks-job"),
		Type:              batchTypes.JobDefinitionTypeContainer,
		Parameters:        map[string]string{"inputFile": "s3://bucket/file"},
		Tags:              map[string]string{"ProjectName": "p", "env": "dev"},
		EksProperties: &batchTypes.EksProperties{
			PodProperties: &batchTypes.EksPodProperties{
				Metadata: &batchTypes.EksMetadata{
					Labels:      map[string]string{"app": "a", "Team": "t"},
					Annotations: map[string]string{"example.com/owner": "me"},
				},
				Containers: []batchTypes.EksContainer{{
					Image: aws.String("busybox"),
					Resources: &batchTypes.EksContainerResourceRequirements{
						Limits: map[string]string{"cpu": "1", "nvidia.com/gpu": "1"},
					},
				}},
			},
		},
	}
}

// User-defined map keys must survive both directions untouched, whatever the
// name of the field that holds them.
func TestToMap_KeepsUserDefinedKeys(t *testing.T) {
	for name, tc := range map[string]struct {
		keyFn func(string) string
		path  []string
	}{
		"pascal": {nil, []string{"EksProperties", "PodProperties", "Metadata", "Containers", "Resources", "Limits", "Labels", "Annotations", "Tags", "Parameters"}},
		"camel":  {toCamelCase, []string{"eksProperties", "podProperties", "metadata", "containers", "resources", "limits", "labels", "annotations", "tags", "parameters"}},
	} {
		t.Run(name, func(t *testing.T) {
			k := tc.path
			m := toMap(eksInput(), tc.keyFn)
			pod := m[k[0]].(map[string]any)[k[1]].(map[string]any)
			meta := pod[k[2]].(map[string]any)
			limits := pod[k[3]].([]any)[0].(map[string]any)[k[4]].(map[string]any)[k[5]]

			for got, want := range map[*any]map[string]any{
				ptr(meta[k[6]]): {"app": "a", "Team": "t"},
				ptr(meta[k[7]]): {"example.com/owner": "me"},
				ptr(limits):     {"cpu": "1", "nvidia.com/gpu": "1"},
				ptr(m[k[8]]):    {"ProjectName": "p", "env": "dev"},
				ptr(m[k[9]]):    {"inputFile": "s3://bucket/file"},
			} {
				if !reflect.DeepEqual(*got, want) {
					t.Errorf("got %v, want %v", *got, want)
				}
			}
		})
	}
}

func ptr(v any) *any { return &v }

func TestToMap_OmitsUnsetValues(t *testing.T) {
	m := toMap(&batch.RegisterJobDefinitionInput{
		JobDefinitionName: aws.String("job"),
		Parameters:        map[string]string{},
		ContainerProperties: &batchTypes.ContainerProperties{
			Image:       aws.String("nginx"),
			Command:     []string{},
			Environment: []batchTypes.KeyValuePair{{Name: aws.String("EMPTY"), Value: aws.String("")}},
		},
	}, nil)

	want := map[string]any{
		"JobDefinitionName": "job",
		"ContainerProperties": map[string]any{
			"Image":       "nginx",
			"Environment": []any{map[string]any{"Name": "EMPTY", "Value": ""}},
		},
	}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("got %#v\nwant %#v", m, want)
	}
}

// The template written by init must read back as the same definition.
func TestToMap_CamelCaseRoundTrip(t *testing.T) {
	want := eksInput()
	got, err := inputFromRendered(toMap(want, toCamelCase))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(toMap(got, nil), toMap(want, nil)) {
		t.Errorf("round trip mismatch:\n got %v\nwant %v", toMap(got, nil), toMap(want, nil))
	}
}
