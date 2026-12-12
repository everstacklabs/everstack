// Shared data policy components: the layout both the organization page
// (cloud app) and the instance page (instance dashboard) are built from.
export {
  PolicyCard,
  PolicyFootnote,
  PolicyGroup,
  PolicyPageShell,
  PolicySection,
  PolicyStatusRow,
  PolicySwitchRow,
} from "./policy-layout";
export {
  ConfirmPolicyChangeDialog,
  PolicyStaleNotice,
  ZERO_RETENTION_EFFECTS,
  ZeroRetentionEffects,
  ZeroRetentionStatus,
  describeZeroRetentionChange,
  type ZeroRetentionChange,
} from "./zero-retention";
export {
  PolicyLoadProblemCard,
  describePolicyLoadError,
  describePolicySaveError,
  type PolicyLoadProblem,
} from "./policy-errors";
