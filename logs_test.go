package batcha

import (
	"context"
	"reflect"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/batch"
	batchTypes "github.com/aws/aws-sdk-go-v2/service/batch/types"
)

type fakeListJobsClient struct {
	input *batch.ListJobsInput
	jobs  []batchTypes.JobSummary
}

func (f *fakeListJobsClient) ListJobs(_ context.Context, in *batch.ListJobsInput, _ ...func(*batch.Options)) (*batch.ListJobsOutput, error) {
	f.input = in
	return &batch.ListJobsOutput{JobSummaryList: f.jobs}, nil
}

func TestLatestJobID(t *testing.T) {
	client := &fakeListJobsClient{jobs: []batchTypes.JobSummary{
		{JobId: aws.String("old"), CreatedAt: aws.Int64(100)},
		{JobId: aws.String("new"), CreatedAt: aws.Int64(300)},
		{JobId: aws.String("mid"), CreatedAt: aws.Int64(200)},
	}}

	id, err := latestJobID(context.Background(), client, "queue", "my-job")
	if err != nil {
		t.Fatal(err)
	}
	if id != "new" {
		t.Errorf("id = %q, want %q", id, "new")
	}

	// One server-side filtered call instead of a capped listing per status.
	in := client.input
	if len(in.Filters) != 1 || aws.ToString(in.Filters[0].Name) != "JOB_DEFINITION" ||
		!reflect.DeepEqual(in.Filters[0].Values, []string{"my-job"}) {
		t.Errorf("unexpected filters: %+v", in.Filters)
	}
	if in.JobStatus != "" || in.MaxResults != nil {
		t.Errorf("jobStatus/maxResults should be unset, got %q / %v", in.JobStatus, in.MaxResults)
	}
}

func TestLatestJobID_NoJobs(t *testing.T) {
	if _, err := latestJobID(context.Background(), &fakeListJobsClient{}, "queue", "my-job"); err == nil {
		t.Fatal("expected an error when no job matches")
	}
}

func TestExtractLogInfo(t *testing.T) {
	t.Run("with_log_stream", func(t *testing.T) {
		job := batchTypes.JobDetail{
			JobId:   aws.String("job-123"),
			JobName: aws.String("my-job"),
			Status:  batchTypes.JobStatusSucceeded,
			Container: &batchTypes.ContainerDetail{
				LogStreamName: aws.String("my-job/default/abc123"),
			},
		}
		group, stream, err := extractLogInfo(job)
		if err != nil {
			t.Fatal(err)
		}
		if group != "/aws/batch/job" {
			t.Errorf("logGroup = %q, want /aws/batch/job", group)
		}
		if stream != "my-job/default/abc123" {
			t.Errorf("logStream = %q, want my-job/default/abc123", stream)
		}
	})

	t.Run("with_custom_log_group", func(t *testing.T) {
		job := batchTypes.JobDetail{
			JobId:   aws.String("job-456"),
			JobName: aws.String("my-job"),
			Status:  batchTypes.JobStatusSucceeded,
			Container: &batchTypes.ContainerDetail{
				LogStreamName: aws.String("my-job/default/def456"),
				LogConfiguration: &batchTypes.LogConfiguration{
					Options: map[string]string{
						"awslogs-group": "/custom/log/group",
					},
				},
			},
		}
		group, stream, err := extractLogInfo(job)
		if err != nil {
			t.Fatal(err)
		}
		if group != "/custom/log/group" {
			t.Errorf("logGroup = %q, want /custom/log/group", group)
		}
		if stream != "my-job/default/def456" {
			t.Errorf("logStream = %q, want my-job/default/def456", stream)
		}
	})

	t.Run("no_log_stream", func(t *testing.T) {
		job := batchTypes.JobDetail{
			JobId:   aws.String("job-789"),
			JobName: aws.String("my-job"),
			Status:  batchTypes.JobStatusPending,
		}
		_, _, err := extractLogInfo(job)
		if err == nil {
			t.Fatal("expected error for job with no log stream")
		}
	})

	t.Run("no_log_stream_with_empty_container", func(t *testing.T) {
		job := batchTypes.JobDetail{
			JobId:     aws.String("job-000"),
			JobName:   aws.String("my-job"),
			Status:    batchTypes.JobStatusSubmitted,
			Container: &batchTypes.ContainerDetail{},
		}
		_, _, err := extractLogInfo(job)
		if err == nil {
			t.Fatal("expected error for job with no log stream")
		}
	})
}
