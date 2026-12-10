// Package rclone wraps the rclone command line tool for backup buckets.
package rclone

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const remote = "DEPLOIO"

type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

type Entry struct {
	Name    string `json:"Name"`
	Size    int64  `json:"Size"`
	ModTime string `json:"ModTime"`
}

type Client struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	DryRun    bool
	Echo      func(cmd string)
}

func (c *Client) CheckRequirements() error {
	if _, err := exec.LookPath("rclone"); err != nil {
		return &Error{"rclone not found. Please install it: brew install rclone"}
	}
	return nil
}

func (c *Client) List(bucket string) ([]Entry, error) {
	args := c.args("lsjson", remotePath(bucket, ""))
	if c.DryRun {
		c.Echo("rclone " + strings.Join(args, " "))
		return nil, nil
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("rclone", args...)
	cmd.Env = append(os.Environ(), c.env()...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, &Error{"rclone command failed: " + strings.TrimSpace(stderr.String())}
	}
	var entries []Entry
	_ = json.Unmarshal(stdout.Bytes(), &entries)
	return entries, nil
}

func (c *Client) Download(bucket, object, destination string) error {
	args := c.args("copyto", remotePath(bucket, object), destination, "--progress", "--stats-one-line")
	c.Echo("rclone " + strings.Join(args, " "))
	if c.DryRun {
		return nil
	}
	cmd := exec.Command("rclone", args...)
	cmd.Env = append(os.Environ(), c.env()...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return &Error{"rclone command failed: rclone " + strings.Join(args, " ")}
	}
	return nil
}

// --s3-no-check-bucket skips the HeadBucket call, which the read-only bucket
// user is not permitted to make.
// See also https://docs.nine.ch/docs/object-storage/object-storage-client-tools#rclone
func (c *Client) args(args ...string) []string {
	return append(args, "--s3-no-check-bucket")
}

func remotePath(bucket, object string) string {
	if object == "" {
		return remote + ":" + bucket
	}
	return remote + ":" + bucket + "/" + object
}

func (c *Client) env() []string {
	prefix := "RCLONE_CONFIG_" + remote + "_"
	return []string{
		prefix + "TYPE=s3",
		prefix + "PROVIDER=Other",
		fmt.Sprintf("%sENDPOINT=%s", prefix, c.Endpoint),
		fmt.Sprintf("%sACCESS_KEY_ID=%s", prefix, c.AccessKey),
		fmt.Sprintf("%sSECRET_ACCESS_KEY=%s", prefix, c.SecretKey),
	}
}
