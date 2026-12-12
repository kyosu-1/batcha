package batcha

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/batch"
	batchTypes "github.com/aws/aws-sdk-go-v2/service/batch/types"
	"github.com/fujiwara/tfstate-lookup/tfstate"
	goconfig "github.com/kayac/go-config"
)

// Version is set by goreleaser via ldflags.
var Version = "dev"

// App is the main application struct.
type App struct {
	config     *Config
	configPath string
}

// New creates a new App by loading the config file.
func New(ctx context.Context, configPath string) (*App, error) {
	cfg, err := LoadConfig(configPath)
	if err != nil {
		return nil, err
	}
	return &App{config: cfg, configPath: configPath}, nil
}

// newBatchClient creates an AWS Batch client from the app's config region.
func (app *App) newBatchClient(ctx context.Context) (*batch.Client, error) {
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(app.config.Region))
	if err != nil {
		return nil, err
	}
	return batch.NewFromConfig(awsCfg), nil
}

// setupPlugins configures the go-config loader with tfstate FuncMaps.
func setupPlugins(ctx context.Context, cfg *Config, loader *goconfig.Loader) error {
	for _, p := range cfg.Plugins {
		if p.Name != "tfstate" {
			continue
		}
		funcMap, err := tfstate.FuncMap(ctx, p.Config.URL)
		if err != nil {
			return fmt.Errorf("failed to load tfstate from %s: %w", p.Config.URL, err)
		}
		loader.Funcs(funcMap)
	}
	return nil
}

// inputFromRendered converts a rendered template into the API input.
//
// encoding/json matches struct field names case-insensitively, so the
// camelCase keys of the template map onto the SDK struct directly, while
// keys of map-typed fields (tags, parameters, labels, ...) are left untouched.
func inputFromRendered(rendered map[string]any) (*batch.RegisterJobDefinitionInput, error) {
	b, err := json.Marshal(rendered)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal job definition: %w", err)
	}
	var input batch.RegisterJobDefinitionInput
	if err := json.Unmarshal(b, &input); err != nil {
		return nil, fmt.Errorf("failed to unmarshal into RegisterJobDefinitionInput: %w", err)
	}
	return &input, nil
}

// loadInput renders the job definition template and converts it into the API input.
func (app *App) loadInput(ctx context.Context) (*batch.RegisterJobDefinitionInput, error) {
	rendered, err := app.render(ctx)
	if err != nil {
		return nil, err
	}
	return inputFromRendered(rendered)
}

// loadNamedInput is loadInput for commands that need the job definition name.
func (app *App) loadNamedInput(ctx context.Context) (*batch.RegisterJobDefinitionInput, string, error) {
	input, err := app.loadInput(ctx)
	if err != nil {
		return nil, "", err
	}
	name := aws.ToString(input.JobDefinitionName)
	if name == "" {
		return nil, "", fmt.Errorf("jobDefinitionName is required in job definition")
	}
	return input, name, nil
}

// inputFromRemote converts a job definition returned by AWS into the
// equivalent RegisterJobDefinitionInput. AWS-managed fields (ARN, revision,
// status, orchestration type) have no counterpart in the input and are dropped.
func inputFromRemote(def batchTypes.JobDefinition) (*batch.RegisterJobDefinitionInput, error) {
	b, err := json.Marshal(def)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal remote definition: %w", err)
	}
	var input batch.RegisterJobDefinitionInput
	if err := json.Unmarshal(b, &input); err != nil {
		return nil, fmt.Errorf("failed to unmarshal remote definition: %w", err)
	}
	return &input, nil
}

// fetchLatestActive returns the ACTIVE job definition with the highest
// revision and the number of ACTIVE revisions. It returns nil when there is
// none. All pages are read: old revisions accumulate and the API gives no
// ordering guarantee.
func fetchLatestActive(ctx context.Context, client batch.DescribeJobDefinitionsAPIClient, name string) (*batchTypes.JobDefinition, int, error) {
	p := batch.NewDescribeJobDefinitionsPaginator(client, &batch.DescribeJobDefinitionsInput{
		JobDefinitionName: aws.String(name),
		Status:            aws.String("ACTIVE"),
	})
	var latest *batchTypes.JobDefinition
	count := 0
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to describe job definitions: %w", err)
		}
		for i := range out.JobDefinitions {
			d := &out.JobDefinitions[i]
			count++
			if latest == nil || aws.ToInt32(d.Revision) > aws.ToInt32(latest.Revision) {
				latest = d
			}
		}
	}
	return latest, count, nil
}
