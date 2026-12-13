package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/distribution/reference"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"

	"github.com/JeronimoMendes/rsand/internal/daemon"
	"github.com/JeronimoMendes/rsand/protocol"
)

// ensureImage resolves an explicit image to its ID so ContainerCreate uses the image we checked.
func (b *Backend) ensureImage(ctx context.Context, image string, progress daemon.Progress) (string, error) {
	ins, err := b.docker.ImageInspect(ctx, image)
	if cerrdefs.IsNotFound(err) {
		if err := b.pullImage(ctx, image, progress); err != nil {
			return "", err
		}
		ins, err = b.docker.ImageInspect(ctx, image)
	}
	if err != nil {
		return "", err
	}
	if ins.Config != nil && ins.Config.Labels[labelForkImage] == "true" {
		return "", protocol.NewError(protocol.ErrUnsupported, "a Fork's image cannot be selected with --image")
	}
	return ins.ID, nil
}

// Pull errors stay in the Server's logs: they may name registry or Host detail.
func (b *Backend) pullImage(ctx context.Context, image string, progress daemon.Progress) error {
	progress(protocol.StatusCreating, "pulling "+image)
	pullFailed := protocol.NewError(protocol.ErrImagePullFailed, "could not pull image "+image)
	auth, err := b.registryAuth(image)
	if err != nil {
		return errors.Join(pullFailed, err)
	}
	pull, err := b.docker.ImagePull(ctx, image, client.ImagePullOptions{RegistryAuth: auth})
	if err == nil {
		err = pull.Wait(ctx)
	}
	if err != nil {
		return errors.Join(pullFailed, err)
	}
	return nil
}

func (b *Backend) registryAuth(image string) (string, error) {
	ref, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return "", err
	}
	domain := reference.Domain(ref)
	cred, ok := b.cfg.RegistryCredentials[domain]
	if !ok {
		return "", nil
	}
	buf, err := json.Marshal(registry.AuthConfig{Username: cred.Username, Password: cred.Password, ServerAddress: domain})
	return base64.URLEncoding.EncodeToString(buf), err
}
