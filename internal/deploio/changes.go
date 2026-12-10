package deploio

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	apps "github.com/ninech/apis/apps/v1alpha1"
	management "github.com/ninech/apis/management/v1alpha1"
)

// The env vars that make Deploio build or release an app again, as set by
// "nctl update app --retry-build" and "--retry-release".
const (
	buildTrigger   = "BUILD_TRIGGER"
	releaseTrigger = "RELEASE_TRIGGER"
)

// AppChange is a change to an app. Fields left empty stay as they are.
type AppChange struct {
	RetryBuild   bool
	RetryRelease bool
	Pause        *bool
	Replicas     *int32
	Size         string
	BasicAuth    *bool
	Env          []EnvChange
	// WorkerSizes and ScheduledSizes hold the new size of jobs, by job name.
	WorkerSizes    map[string]string
	ScheduledSizes map[string]string
}

// EnvChange sets or removes one env var, at runtime or at build time.
type EnvChange struct {
	Name   string
	Value  string
	Build  bool
	Remove bool
}

func (change EnvChange) apply(env apps.EnvVars) apps.EnvVars {
	if !change.Remove {
		return setEnv(env, change.Name, change.Value)
	}
	return slices.DeleteFunc(env, func(v apps.EnvVar) bool { return v.Name == change.Name })
}

func setEnv(env apps.EnvVars, name, value string) apps.EnvVars {
	for i := range env {
		if env[i].Name == name {
			env[i].Value = value
			return env
		}
	}
	return append(env, apps.EnvVar{Name: name, Value: value})
}

// UpdateApp applies a change to an app. In a dry run it does nothing.
func (c *Client) UpdateApp(project, name string, change AppChange) error {
	if c.DryRun {
		return nil
	}
	client, err := c.in(project)
	if err != nil {
		return err
	}
	ctx := context.Background()
	app := &apps.Application{}
	if err := client.GetObject(ctx, name, app); err != nil {
		return failed(err)
	}

	config := &app.Spec.ForProvider.Config
	now := time.Now().UTC().Format(time.RFC3339)
	if change.RetryBuild {
		app.Spec.ForProvider.BuildEnv = setEnv(app.Spec.ForProvider.BuildEnv, buildTrigger, now)
	}
	if change.RetryRelease {
		config.Env = setEnv(config.Env, releaseTrigger, now)
	}
	if change.Pause != nil {
		app.Spec.ForProvider.Paused = *change.Pause
	}
	if change.Replicas != nil {
		config.Replicas = change.Replicas
	}
	if change.BasicAuth != nil {
		config.EnableBasicAuth = change.BasicAuth
	}
	if change.Size != "" {
		config.Size = apps.ApplicationSize(change.Size)
	}

	for i, job := range config.WorkerJobs {
		if size, ok := change.WorkerSizes[job.Name]; ok {
			config.WorkerJobs[i].Size = new(apps.ApplicationSize(size))
		}
	}
	for i, job := range config.ScheduledJobs {
		if size, ok := change.ScheduledSizes[job.Name]; ok {
			config.ScheduledJobs[i].Size = new(apps.ApplicationSize(size))
		}
	}

	for _, env := range change.Env {
		if env.Build {
			app.Spec.ForProvider.BuildEnv = env.apply(app.Spec.ForProvider.BuildEnv)
		} else {
			config.Env = env.apply(config.Env)
		}
	}

	err = client.Update(ctx, app)
	c.ForgetApps()
	return failed(err)
}

// LabelProject sets labels given as KEY=VALUE and removes those given as
// KEY-. In a dry run it does nothing.
func (c *Client) LabelProject(name string, changes []string) error {
	if c.DryRun {
		return nil
	}
	base, err := c.api()
	if err != nil {
		return err
	}
	org, err := base.Organization()
	if err != nil {
		return failed(err)
	}
	client, err := c.in(org)
	if err != nil {
		return err
	}
	ctx := context.Background()
	project := &management.Project{}
	if err := client.GetObject(ctx, name, project); err != nil {
		return failed(err)
	}
	labels := maps.Clone(project.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	for _, change := range changes {
		if key, ok := strings.CutSuffix(change, "-"); ok && !strings.Contains(change, "=") {
			delete(labels, key)
			continue
		}
		key, value, _ := strings.Cut(change, "=")
		labels[key] = value
	}
	project.Labels = labels
	return failed(client.Update(ctx, project))
}

// TagProject adds tags. Tags are labels with an empty value; a tag given as
// KEY=VALUE is set as is.
func (c *Client) TagProject(name string, tags []string) error {
	changes := make([]string, len(tags))
	for i, tag := range tags {
		changes[i] = tag
		if !strings.Contains(tag, "=") {
			changes[i] = tag + "="
		}
	}
	return c.LabelProject(name, changes)
}

func (c *Client) UntagProject(name string, tags []string) error {
	changes := make([]string, len(tags))
	for i, tag := range tags {
		key, _, _ := strings.Cut(tag, "=")
		changes[i] = key + "-"
	}
	return c.LabelProject(name, changes)
}
