//go:build local_lite

package auth

import (
	"context"
)

func (*Service) startOIDCInternal(context.Context, bool, bool, string) (string, string, error) {
	return "", "", ErrFeatureUnavailableInLocalMode
}

func (*Service) CompleteOIDCWithOptions(context.Context, string, string, string, string, OIDCCompleteOptions) (*OIDCCompleteResult, error) {
	return nil, ErrFeatureUnavailableInLocalMode
}
