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
	_ = tenter.RestrictWithTCPFence
	_ = tenter.AccessResolveUnix
	_ = tenter.HandledAccess
	_ = tenter.GrantKindPath
	_ = tenter.TCPUnfenced
	_ = tenter.TCPFenced
	_ = tenter.NetworkAccessNone
	_ = tenter.NetworkAccessProxy
	_ = tenter.LocalTCPDeny
	_ = tenter.LocalTCPAllow
	_ = tenter.UntrustedModeLog
	_ = tenter.UntrustedModeEnforce
	_ = tenter.MissingRefuse
	_ = tenter.MissingSkip
	_ = tenter.MissingForbid
	_ = tenter.ReadOnlyTypeFile
	_ = tenter.DailyLeaseBytes
	_ = tenter.MaxGuardedBodyBytes
	_ = tenter.ErrDailyBudgetSpent
	_ = tenter.LoadPolicy
	_ = tenter.ParsePolicy
	_ = tenter.FillPlaceholders
	_ = tenter.ExpandEnvSet
	_ = tenter.ApprovalStorePath
	_ = tenter.CheckApprovalStore
	_ = tenter.CheckDevptsWithoutNamespaces
	_ = tenter.ErrUndeclaredPlaceholder
	_ = tenter.Confined
	_ = tenter.CheckApproval
	_ = tenter.ErrNotApproved
	_ = tenter.ErrLayerDropped
	_ = tenter.PlaceholderKindDir
	_ = tenter.PlaceholderKindFile
	_ = tenter.PlaceholderDefaultStartRoot
	_ = tenter.LoadGrants
	_ = tenter.CheckEnv
	_ = tenter.CheckNetwork
	_ = tenter.ReadCredential
	_ = tenter.KeptEnvironment
	_ = tenter.ProgramEnvironment
	_ = tenter.ProtectedFiles
	_ = tenter.CheckProtectedFiles
	_ = tenter.CheckProtectedFilesUnderReadOnlyPaths
	_ = tenter.ResolveReadOnlyPaths
	_ = tenter.NewProxyServer
	_ = tenter.ListenProxyUnix
	_ = tenter.ProxyUnixLockPath
	_ = tenter.SystemProxyNetwork
	_ = tenter.NewEventWriter
	_ = tenter.NewBudgetCounter
	_ = tenter.NewDailyCounter
	_ = tenter.DailyLockPath
	_ = tenter.GrantsOf
	_ = tenter.ResolvePathGrants
	_ = tenter.ResolveGitCheckTrees
	_ = tenter.SnapshotGitPlaces
	_ = tenter.CheckGitPlaces
	_ = tenter.JudgeGitChange
	_ = tenter.JudgeGitPlaces
	_ = tenter.LocateGitRepository
	_ = tenter.ReadGitIndexGitlinks
	_ = tenter.WalkWatchedGitDirectory
	_ = tenter.GitJudgment.Found
	_ = tenter.GitJudgment.Rename
	_ = tenter.GitWatchNames
	_ = tenter.GitWatchWrites
	_ = (*tenter.GitRecord).MarshalBinary
	_ = (*tenter.GitRecord).UnmarshalBinary
	_ = tenter.RulesFromPathGrants
	_ = tenter.ExpandGrantPath
	_ = tenter.GrantAccess
	_ = tenter.ContractOf
	_ = tenter.OpenBeneath
	_ = tenter.OpenRegularBeneath
	_ = tenter.NetworkPolicy.TCPFence
	_ = tenter.NetworkPolicy.TCPConnectPorts
	_ = (*tenter.ProxyServer).Serve
	_ = (*tenter.ProxyServer).ServeByHost
	_ = (*tenter.ProxyServer).Shutdown
	_ = (*tenter.EventWriter).Failure
	_ = (*tenter.EventWriter).Lost
	_ = (*tenter.EventWriter).Start
	_ = (*tenter.EventWriter).Connect
	_ = (*tenter.EventWriter).Request
	_ = (*tenter.EventWriter).Close
	_ = (*tenter.EventWriter).Refused
	_ = (*tenter.EventWriter).End
	_ = (*tenter.EventWriter).Budget
	_ = (*tenter.BudgetCounter).ReturnLease
	_ = (*tenter.DailyCounter).Spend
	_ = (*tenter.DailyCounter).Return
	_ = (*tenter.DailyCounter).Day

	_ tenter.Rule
	_ tenter.FileIdentity
	_ tenter.TCPFence
	_ tenter.Grant
	_ tenter.GrantPlaces
	_ tenter.Placeholder
	_ tenter.PathGrant
	_ tenter.Policy
	_ tenter.ReadOnlyPath
	_ tenter.GitCheckEntry
	_ tenter.GitCheckTree
	_ tenter.GitRecord
	_ tenter.GitRepository
	_ tenter.GitWatchKind
	_ tenter.GitAddWatch
	_ tenter.GitFinding
	_ tenter.GitRename
	_ tenter.GitChange
	_ tenter.ReadOnlyMount
	_ tenter.SkippedReadOnlyPath
	_ tenter.ForbiddenPath
	_ tenter.ReadOnlyPlan
	_ tenter.EnvPolicy
	_ tenter.NetworkPolicy
	_ tenter.ProxyPolicy
	_ tenter.TrustedRoute
	_ tenter.TokenFile
	_ tenter.CredentialPolicy
	_ tenter.UntrustedPolicy
	_ tenter.BudgetPolicy
	_ tenter.DailyPolicy
	_ tenter.ProtectedFile
	_ tenter.ProxyServer
	_ tenter.ProxyConfig
	_ tenter.ProxyRoute
	_ tenter.ProxyCredentialSource
	_ tenter.ProxyTokenSource
	_ tenter.ProxyBudgets
	_ tenter.BudgetCounter
	_ tenter.DailyBudget
	_ tenter.DailyCounter
	_ tenter.ProxyNetwork
	_ tenter.EventWriter
	_ tenter.Contract
	_ tenter.InsideContract
	_ tenter.OutsideContract
)
