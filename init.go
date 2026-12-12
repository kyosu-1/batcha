package batcha

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/batch"
	"gopkg.in/yaml.v2"
)

// InitOption holds options for the init command.
type InitOption struct {
	JobDefinitionName string
	Region            string
	OutputDir         string
}

// Init fetches an active job definition from AWS and generates config + template files.
func Init(ctx context.Context, opt InitOption) error {
	region := opt.Region
	if region == "" {
		region = os.Getenv("AWS_REGION")
	}
	if region == "" {
		region = os.Getenv("AWS_DEFAULT_REGION")
	}

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return fmt.Errorf("failed to load AWS config: %w", err)
	}
	client := batch.NewFromConfig(awsCfg)

	latest, _, err := fetchLatestActive(ctx, client, opt.JobDefinitionName)
	if err != nil {
		return err
	}
	if latest == nil {
		return fmt.Errorf("no active job definition found for %q", opt.JobDefinitionName)
	}

	// Drop AWS-managed fields and unset values, and use camelCase keys
	// (user-defined map keys such as tags and labels are kept as-is).
	input, err := inputFromRemote(*latest)
	if err != nil {
		return err
	}
	formatted, err := formatJSON(input, toCamelCase)
	if err != nil {
		return fmt.Errorf("failed to format job definition: %w", err)
	}

	// Write job-definition.json
	jobDefPath := filepath.Join(opt.OutputDir, "job-definition.json")
	if err := os.WriteFile(jobDefPath, append(formatted, '\n'), 0644); err != nil {
		return fmt.Errorf("failed to write %s: %w", jobDefPath, err)
	}
	fmt.Printf("Created %s\n", jobDefPath)

	// Write batcha.yml
	cfg := Config{
		Region:        region,
		JobDefinition: "job-definition.json",
	}
	cfgBytes, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}
	cfgPath := filepath.Join(opt.OutputDir, "batcha.yml")
	if err := os.WriteFile(cfgPath, cfgBytes, 0644); err != nil {
		return fmt.Errorf("failed to write %s: %w", cfgPath, err)
	}
	fmt.Printf("Created %s\n", cfgPath)

	return nil
}
