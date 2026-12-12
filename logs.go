package batcha

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/batch"
	batchTypes "github.com/aws/aws-sdk-go-v2/service/batch/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
)

// LogsOption holds options for the logs command.
type LogsOption struct {
	JobID    string
	JobQueue string
	Follow   bool
	Since    time.Duration
}

// Logs fetches and displays CloudWatch logs for a Batch job.
func (app *App) Logs(ctx context.Context, opt LogsOption) error {
	// Resolve job queue: CLI flag > config
	if opt.JobQueue == "" {
		opt.JobQueue = app.config.JobQueue
	}

	batchClient, err := app.newBatchClient(ctx)
	if err != nil {
		return fmt.Errorf("failed to load AWS config: %w", err)
	}

	jobID := opt.JobID
	if jobID == "" {
		// Find the latest job from queue using job definition name
		jobID, err = app.findLatestJobID(ctx, batchClient, opt.JobQueue)
		if err != nil {
			return err
		}
	}

	// Get job details to find log stream
	descOut, err := batchClient.DescribeJobs(ctx, &batch.DescribeJobsInput{
		Jobs: []string{jobID},
	})
	if err != nil {
		return fmt.Errorf("failed to describe job: %w", err)
	}
	if len(descOut.Jobs) == 0 {
		return fmt.Errorf("job %s not found", jobID)
	}

	job := descOut.Jobs[0]
	logGroup, logStream, err := extractLogInfo(job)
	if err != nil {
		return err
	}

	fmt.Printf("Job: %s (%s)\n", aws.ToString(job.JobName), aws.ToString(job.JobId))
	fmt.Printf("Log: %s / %s\n", logGroup, logStream)
	fmt.Println("---")

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(app.config.Region))
	if err != nil {
		return fmt.Errorf("failed to load AWS config: %w", err)
	}
	cwlClient := cloudwatchlogs.NewFromConfig(awsCfg)

	input := &cloudwatchlogs.GetLogEventsInput{
		LogGroupName:  aws.String(logGroup),
		LogStreamName: aws.String(logStream),
		StartFromHead: aws.Bool(true),
	}
	if opt.Since > 0 {
		// Keep reading from the head: with StartFromHead=false only the
		// newest page inside the window would be returned.
		input.StartTime = aws.Int64(time.Now().Add(-opt.Since).UnixMilli())
	}

	var prevToken string
	for {
		out, err := cwlClient.GetLogEvents(ctx, input)
		if err != nil {
			return fmt.Errorf("failed to get log events: %w", err)
		}

		for _, event := range out.Events {
			ts := time.UnixMilli(aws.ToInt64(event.Timestamp))
			fmt.Printf("%s  %s\n", ts.Format(time.RFC3339), aws.ToString(event.Message))
		}

		nextToken := aws.ToString(out.NextForwardToken)
		noNewEvents := nextToken == prevToken && len(out.Events) == 0

		if !opt.Follow {
			// In non-follow mode, paginate until no more events
			if noNewEvents {
				break
			}
			prevToken = nextToken
			input.NextToken = out.NextForwardToken
			input.StartTime = nil
			continue
		}

		// In follow mode, wait for new events or job completion
		if noNewEvents {
			done, err := app.isJobDone(ctx, batchClient, jobID)
			if err != nil {
				return err
			}
			if done {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
		prevToken = nextToken
		input.NextToken = out.NextForwardToken
		input.StartTime = nil
	}
	return nil
}

// findLatestJobID finds the most recent job for the configured job definition.
func (app *App) findLatestJobID(ctx context.Context, client *batch.Client, jobQueue string) (string, error) {
	if jobQueue == "" {
		return "", fmt.Errorf("job queue is required to find latest job: set job_queue in config or use --job-queue flag")
	}

	_, name, err := app.loadNamedInput(ctx)
	if err != nil {
		return "", err
	}
	return latestJobID(ctx, client, jobQueue, name)
}

// latestJobID returns the most recently created job in the queue that used
// any revision of the named job definition, regardless of its status.
func latestJobID(ctx context.Context, client batch.ListJobsAPIClient, jobQueue, name string) (string, error) {
	// With a filter, ListJobs ignores jobStatus and returns jobs in every
	// status, most recently created first.
	out, err := client.ListJobs(ctx, &batch.ListJobsInput{
		JobQueue: aws.String(jobQueue),
		Filters: []batchTypes.KeyValuesPair{
			{Name: aws.String("JOB_DEFINITION"), Values: []string{name}},
		},
	})
	if err != nil {
		return "", fmt.Errorf("failed to list jobs in queue %q: %w", jobQueue, err)
	}
	if len(out.JobSummaryList) == 0 {
		return "", fmt.Errorf("no jobs found for %q in queue %q", name, jobQueue)
	}
	latest := out.JobSummaryList[0]
	for _, j := range out.JobSummaryList[1:] {
		if aws.ToInt64(j.CreatedAt) > aws.ToInt64(latest.CreatedAt) {
			latest = j
		}
	}
	return aws.ToString(latest.JobId), nil
}

// extractLogInfo extracts CloudWatch log group and stream from a job.
func extractLogInfo(job batchTypes.JobDetail) (logGroup, logStream string, err error) {
	if job.Container != nil && job.Container.LogStreamName != nil {
		logStream = aws.ToString(job.Container.LogStreamName)
	}
	if logStream == "" {
		return "", "", fmt.Errorf("no log stream found for job %s (job may not have started yet, status: %s)",
			aws.ToString(job.JobId), job.Status)
	}

	// Determine log group from logConfiguration or use default
	logGroup = "/aws/batch/job"
	if job.Container != nil && job.Container.LogConfiguration != nil {
		if group, ok := job.Container.LogConfiguration.Options["awslogs-group"]; ok {
			logGroup = group
		}
	}
	return logGroup, logStream, nil
}

// isJobDone checks if the job has reached a terminal state.
func (app *App) isJobDone(ctx context.Context, client *batch.Client, jobID string) (bool, error) {
	out, err := client.DescribeJobs(ctx, &batch.DescribeJobsInput{
		Jobs: []string{jobID},
	})
	if err != nil {
		return false, fmt.Errorf("failed to describe job: %w", err)
	}
	if len(out.Jobs) == 0 {
		return true, nil
	}
	switch out.Jobs[0].Status {
	case batchTypes.JobStatusSucceeded, batchTypes.JobStatusFailed:
		return true, nil
	}
	return false, nil
}
