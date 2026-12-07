package agentservice

import (
	"context"
	"fennec/internal/servicescope"
	"fennec/internal/setup"
)

type Service struct {
	Scope    servicescope.Scope
	resident bool
}

func Default(home string) Service { return Service{Scope: servicescope.Default(home), resident: true} }

func (service Service) ApplyCredential(ctx context.Context, push setup.NativeCredentialPush) (setup.NativeCredentialPushResult, error) {
	result, err := setup.ApplyNativeCredential(ctx, service.Scope.Home, push)
	if err == nil && result.Written && !service.resident {
		err = service.bumpCredentials(setup.NativeCredentialAgent(push.Name))
	}
	return result, err
}

func (service Service) WatchCredentials(ctx context.Context, request setup.NativeCredentialWatch) (setup.NativeCredentialChanges, error) {
	return setup.WatchNativeCredentials(ctx, service.Scope.Home, request)
}

func (service Service) SyncMagpie(ctx context.Context, files map[string]string) (setup.CredentialMigrationReport, error) {
	return setup.SyncMagpieCredentials(ctx, service.Scope.Home, files)
}

func (service Service) ApplyAccounts(ctx context.Context, request setup.ModelAccountsRequest) (setup.ModelAccountsResult, error) {
	return setup.ApplyNativeAccounts(ctx, service.Scope.Home, request)
}

func (service Service) PrepareLogin(ctx context.Context, login setup.NativeLogin) error {
	return setup.PrepareNativeLogin(ctx, service.Scope.Home, login)
}

func (service Service) ActivateLogin(ctx context.Context, login setup.NativeLogin) error {
	return setup.ActivateNativeLogin(ctx, service.Scope.Home, login)
}

func (service Service) DiscardLogin(ctx context.Context, login setup.NativeLogin) error {
	return setup.DiscardNativeLogin(ctx, service.Scope.Home, login)
}

func (service Service) Account(id string) (setup.NativeAccountView, error) {
	return setup.NativeCloudAccount(service.Scope.Home, id)
}

func (service Service) Logout(ctx context.Context, id string) (setup.NativeAccountView, error) {
	return setup.ClearCloudNativeAccount(ctx, service.Scope.Home, id)
}

func (service Service) NativeModels(ctx context.Context, id string, refresh bool) (setup.NativeModelState, error) {
	if !service.resident {
		return setup.StoredNativeModels(ctx, service.Scope.Home, id)
	}
	return setup.NativeModels(ctx, service.Scope.Home, id, refresh)
}

func (service Service) SetNativeModel(ctx context.Context, choice setup.NativeModelSelection) (setup.NativeModelState, error) {
	return setup.SetNativeModelWithRefresh(ctx, service.Scope.Home, choice, service.resident)
}
