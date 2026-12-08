// facade_test.go names every symbol the public package exports, so a dropped export fails the build.

package tenter_test

import "github.com/Knatte18/tenter/tenter"

// Every export of the public package, each named once.
var (
	_ = tenter.Version
	_ = tenter.CheckKernel
	_ = tenter.LandlockABI
	_ = tenter.CheckLegacyTIOCSTI
	_ = tenter.Restrict
	_ = tenter.AccessResolveUnix
	_ = tenter.HandledAccess
	_ = tenter.GrantKindPath
	_ = tenter.LoadGrants
	_ = tenter.GrantsOf
	_ = tenter.ResolvePathGrants
	_ = tenter.RulesFromPathGrants
	_ = tenter.ExpandGrantPath
	_ = tenter.GrantAccess
	_ = tenter.ContractOf
	_ = tenter.OpenBeneath
	_ = tenter.OpenRegularBeneath

	_ tenter.Rule
	_ tenter.Grant
	_ tenter.GrantPlaces
	_ tenter.PathGrant
	_ tenter.Contract
	_ tenter.InsideContract
	_ tenter.OutsideContract
)
