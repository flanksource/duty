package connection

import (
	gocontext "context"

	"github.com/flanksource/commons/http/middlewares/awssigv4"
)

func (in *cachedAWSConfig) sigV4Credentials() awssigv4.CredentialsProvider {
	return awssigv4.CredentialsProviderFunc(func(ctx gocontext.Context) (awssigv4.Credentials, error) {
		value, err := in.Credentials.Retrieve(ctx)
		if err != nil {
			return awssigv4.Credentials{}, err
		}
		result := awssigv4.Credentials{AccessKeyID: value.AccessKeyID, SecretAccessKey: value.SecretAccessKey, SessionToken: value.SessionToken}
		if value.CanExpire {
			result.Expires = value.Expires
		}
		return result, nil
	})
}
