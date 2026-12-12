package batcha

import (
	"context"
	"fmt"
	"reflect"

	"github.com/aws/aws-sdk-go-v2/aws"
)

// RegisterOption holds options for the register command.
type RegisterOption struct {
	DryRun bool
}

// Register renders and registers the job definition with AWS Batch.
func (app *App) Register(ctx context.Context, opt RegisterOption) error {
	input, err := app.loadInput(ctx)
	if err != nil {
		return err
	}

	if opt.DryRun {
		formatted, err := formatJSON(input, nil)
		if err != nil {
			return fmt.Errorf("failed to format JSON: %w", err)
		}
		fmt.Println(string(formatted))
		return nil
	}

	client, err := app.newBatchClient(ctx)
	if err != nil {
		return fmt.Errorf("failed to load AWS config: %w", err)
	}

	// Skip registration when the latest active revision already matches.
	// This check is best-effort: on any failure we fall through and register.
	if name := aws.ToString(input.JobDefinitionName); name != "" {
		if latest, _, err := fetchLatestActive(ctx, client, name); err == nil && latest != nil {
			if remote, err := inputFromRemote(*latest); err == nil && reflect.DeepEqual(toMap(remote, nil), toMap(input, nil)) {
				fmt.Printf("No changes detected. Skip registration. (current revision: %d)\n", aws.ToInt32(latest.Revision))
				return nil
			}
		}
	}

	result, err := client.RegisterJobDefinition(ctx, input)
	if err != nil {
		return fmt.Errorf("failed to register job definition: %w", err)
	}

	fmt.Printf("Registered: %s revision %d\n",
		aws.ToString(result.JobDefinitionName),
		aws.ToInt32(result.Revision),
	)
	return nil
}
