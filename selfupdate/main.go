package selfupdate

import (
	"context"
	"errors"
	"flag"
	"time"

	"github.com/sirupsen/logrus"
)

// Command is the first argument that runs Main instead of the agent or relay.
const Command = "self-update"

// Main runs the helper: it replaces one container and records the result.
// args are the arguments after Command. These flags are a contract between
// releases: an old agent or relay starts the new version's helper with them.
//
//	--container  id of the container to replace
//	--name       its name, which the new container takes over
//	--image      the image reference to run
//	--result-file   where to record the outcome (Result)
//	--health-file   optional: the marker the new process writes once it works
//
// It returns an error only for problems that may go away when the helper is
// restarted; a failed update that was rolled back is recorded and returns nil.
func Main(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet(Command, flag.ContinueOnError)
	opts := &ReplaceOptions{}
	var resultFile string
	fs.StringVar(&opts.ContainerID, "container", "", "")
	fs.StringVar(&opts.Name, "name", "", "")
	fs.StringVar(&opts.Image, "image", "", "")
	fs.StringVar(&opts.HealthFile, "health-file", "", "")
	fs.StringVar(&resultFile, "result-file", "", "")
	fs.DurationVar(&opts.HealthTimeout, "health-timeout", DefaultHealthTimeout, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if opts.ContainerID == "" || opts.Name == "" || opts.Image == "" || resultFile == "" {
		return errors.New("--container, --name, --image and --result-file are required")
	}

	d, err := New()
	if err != nil {
		return err
	}
	defer d.Close()

	// the agent or relay being replaced may stop us with it: keep going
	ctx = context.WithoutCancel(ctx)
	ctx, cancel := context.WithTimeout(ctx, opts.HealthTimeout+5*time.Minute)
	defer cancel()

	res := &Result{Target: opts.Image, OK: true}
	if err = d.Replace(ctx, opts); err != nil {
		res.OK, res.Message = false, err.Error()
	}
	if werr := writeResult(resultFile, res); werr != nil {
		logrus.WithError(werr).Error("recording the update result failed")
	}
	return nil
}
