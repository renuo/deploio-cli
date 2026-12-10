package deploio

import (
	"context"
	"errors"
	"fmt"
	"io"

	apps "github.com/ninech/apis/apps/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/client-go/util/exec"
	"k8s.io/kubectl/pkg/scheme"
	"k8s.io/kubectl/pkg/util/term"
)

// Apps built with buildpacks need their launcher to get their environment.
const (
	buildpackLauncher = "/cnb/lifecycle/launcher"
	buildpackShell    = "/bin/bash"
	dockerfileShell   = "/bin/sh"
)

// Exec runs a command in a ready replica of the app, or a shell when command
// is empty. It uses the terminal of the process.
func (c *Client) Exec(ctx context.Context, project, app string, command []string, in io.Reader, out, errOut io.Writer) error {
	client, err := c.in(project)
	if err != nil {
		return err
	}
	release, err := c.latestRelease(ctx, client, project, app)
	if err != nil {
		return failed(err)
	}
	replica := readyReplica(release.Status.AtProvider.ReplicaObservation)
	if replica == "" {
		return &Error{"No running replica found for " + app + "."}
	}
	config, err := runtimeConfig(ctx, client)
	if err != nil {
		return failed(err)
	}
	err = remoteCommand(ctx, config, project, replica,
		replicaCommand(release.Spec.ForProvider.DockerfileBuild, command), in, out, errOut)
	if exit, ok := errors.AsType[exec.CodeExitError](err); ok {
		return ExitCode(exit.Code)
	}
	return failed(err)
}

// ExitCode is the exit code of a command that ran in an app and failed.
type ExitCode int

func (e ExitCode) Error() string { return fmt.Sprintf("command exited with code %d", int(e)) }

func readyReplica(replicas []apps.ReplicaObservation) string {
	for _, replica := range replicas {
		if replica.Status == apps.ReplicaStatusReady {
			return replica.ReplicaName
		}
	}
	return ""
}

func replicaCommand(dockerfile bool, command []string) []string {
	switch {
	case dockerfile && len(command) == 0:
		return []string{dockerfileShell}
	case dockerfile:
		return command
	case len(command) == 0:
		return []string{buildpackLauncher, buildpackShell}
	default:
		return append([]string{buildpackLauncher}, command...)
	}
}

// remoteCommand is the exec of nctl: a TTY in raw mode when stdin is a
// terminal, plain streams otherwise.
func remoteCommand(ctx context.Context, config *rest.Config, namespace, pod string, command []string,
	in io.Reader, out, errOut io.Writer) error {
	core, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	tty := term.TTY{In: in, Out: out}
	tty.Raw = tty.IsTerminalIn()
	var sizes remotecommand.TerminalSizeQueue
	if tty.Raw {
		errOut = nil
		if queue := tty.MonitorSize(tty.GetSize()); queue != nil {
			sizes = terminalSizes{queue}
		}
	}
	return tty.Safe(func() error {
		request := core.CoreV1().RESTClient().Post().
			Namespace(namespace).Resource("pods").Name(pod).SubResource("exec").
			VersionedParams(&corev1.PodExecOptions{
				Command: command,
				Stdin:   true,
				Stdout:  true,
				Stderr:  errOut != nil,
				TTY:     tty.Raw,
			}, scheme.ParameterCodec)
		executor, err := remotecommand.NewSPDYExecutor(config, "POST", request.URL())
		if err != nil {
			return err
		}
		err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{
			Stdin: in, Stdout: out, Stderr: errOut, Tty: tty.Raw, TerminalSizeQueue: sizes,
		})
		if errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	})
}

type terminalSizes struct{ queue term.TerminalSizeQueue }

func (t terminalSizes) Next() *remotecommand.TerminalSize {
	size := t.queue.Next()
	if size == nil {
		return nil
	}
	return &remotecommand.TerminalSize{Width: size.Width, Height: size.Height}
}
