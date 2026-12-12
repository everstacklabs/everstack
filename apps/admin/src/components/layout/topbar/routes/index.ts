import { type RouteActions } from '../types'
import { VaultApiKeysActions, VaultConfigActions, VaultLlmProvidersActions } from './vault'
import {
  SettingsEventsActions,
  SettingsBillingActions,
  IntegrationsActions,
  SettingsSSHKeysActions,
  SettingsMembersActions,
  SettingsGeneralActions,
  SettingsGatewayActions,
} from './settings'
import { StorageActions } from './storage'
import {
  ObservabilityLogsActions,
  ObservabilityTracesActions,
  ObservabilityIssuesActions,
  ObservabilityMetricsActions,
  ObservabilityOutcomesActions,
  ObservabilitySessionsActions,
  ObservabilityUsersActions,
  ObservabilityAlertsActions,
  ObservabilitySavedQueriesActions,
} from './observability'
import {
  EvaluationsHomeActions,
  EvaluationsDatasetsActions,
  EvaluationsDatasetsDetailActions,
  EvaluationsRunsActions,
  EvaluationsRunsNewActions,
  EvaluationsRunsDetailActions,
  EvaluationsRunsCompareActions,
  EvaluationsScoreConfigsActions,
  EvaluationsScoreConfigsNewActions,
  EvaluationsOnlineEvalsActions,
  EvaluationsAnnotationQueuesActions,
  EvaluationsAnnotationQueuesNewActions,
  EvaluationsAnnotationQueuesDetailActions,
  EvaluationsPlaygroundActions,
  EvaluationsPlaygroundsActions,
  EvaluationsPromptsLibraryActions,
  EvaluationsPromptsLibraryDetailActions,
  EvaluationsPromptsCompareActions,
} from './evaluations'
import { LicenseStatusAndUsageActions } from './license'
import { AccountProfileActions } from './account'
import {
  GatewayConfigActions,
  GatewayMcpGatewayActions,
  GatewayA2aActions,
  GatewayBotsActions,
} from './gateway'
import {
  DeploymentsFunctionsActions,
  DeploymentsStudioActions,
  DeploymentsStudioNewActions,
  DeploymentsSandboxesActions,
  DeploymentsSandboxesNewActions,
  DeploymentsAgentsActions,
  DeploymentsAgentsDetailActions,
  DeploymentsAgentsOpenAISessionDetailActions,
  DeploymentsAgentsSessionDetailActions,
  DeploymentsMemoryActions,
  DeploymentsMemoryDetailActions,
  DeploymentsChannelsActions,
  DeploymentsVoiceActions,
} from './deployments'
import { ChatActions } from './chat'
import { SitesActions, SitesDetailTopbarActions } from './sites'
export const routeActions: RouteActions = {
  '/chat': {
    '': ChatActions,
  },
  '/vault': {
    '/api-keys': VaultApiKeysActions,
    '/config': VaultConfigActions,
    '/llm-providers': VaultLlmProvidersActions,
  },
  '/observability': {
    '/logs': ObservabilityLogsActions,
    '/traces': ObservabilityTracesActions,
    '/issues': ObservabilityIssuesActions,
    '/metrics': ObservabilityMetricsActions,
    '/outcomes': ObservabilityOutcomesActions,
    '/alerts': ObservabilityAlertsActions,
    '/sessions': ObservabilitySessionsActions,
    '/users': ObservabilityUsersActions,
    '/saved-queries': ObservabilitySavedQueriesActions,
  },
  '/settings': {
    '/general': SettingsGeneralActions,
    '/gateway': SettingsGatewayActions,
    '/events': SettingsEventsActions,
    '/billing': SettingsBillingActions,
    '/integrations': IntegrationsActions,
    '/ssh-keys': SettingsSSHKeysActions,
    '/team': SettingsMembersActions,
    '/members': SettingsMembersActions,
  },
  '/license': {
    '/status-and-usage': LicenseStatusAndUsageActions,
  },
  '/account': {
    '/profile': AccountProfileActions,
  },
  '/gateway': {
    '/config': GatewayConfigActions,
    '/mcp': GatewayMcpGatewayActions,
    '/a2a': GatewayA2aActions,
    '/bots': GatewayBotsActions,
  },
  '/evaluations': {
    '': EvaluationsHomeActions,
    '/datasets': EvaluationsDatasetsActions,
    '/datasets/*': EvaluationsDatasetsDetailActions,
    '/playground': EvaluationsPlaygroundActions,
    '/playgrounds': EvaluationsPlaygroundsActions,
    '/prompts-library': EvaluationsPromptsLibraryActions,
    '/prompts-library/compare': EvaluationsPromptsCompareActions,
    '/prompts-library/*': EvaluationsPromptsLibraryDetailActions,
    '/runs': EvaluationsRunsActions,
    '/runs/new': EvaluationsRunsNewActions,
    '/runs/compare': EvaluationsRunsCompareActions,
    '/runs/*': EvaluationsRunsDetailActions,
    '/score-configs': EvaluationsScoreConfigsActions,
    '/score-configs/new': EvaluationsScoreConfigsNewActions,
    '/online-evals': EvaluationsOnlineEvalsActions,
    '/annotation-queues': EvaluationsAnnotationQueuesActions,
    '/annotation-queues/new': EvaluationsAnnotationQueuesNewActions,
    '/annotation-queues/*': EvaluationsAnnotationQueuesDetailActions,
  },
  '/storage': {
    '/overview': StorageActions,
  },
  '/sites': {
    '': SitesActions,
    '/*': SitesDetailTopbarActions,
  },
  '/deployments': {
    '/functions': DeploymentsFunctionsActions,
    '/agents': DeploymentsAgentsActions,
    '/agents/*': DeploymentsAgentsDetailActions,
    '/agents/sessions/*': DeploymentsAgentsSessionDetailActions,
    '/agents/openai-sessions/*': DeploymentsAgentsOpenAISessionDetailActions,
    '/studio': DeploymentsStudioActions,
    '/studio/new': DeploymentsStudioNewActions,
    '/sandboxes': DeploymentsSandboxesActions,
    '/sandboxes/new': DeploymentsSandboxesNewActions,
    '/memory': DeploymentsMemoryActions,
    '/memory/*': DeploymentsMemoryDetailActions,
    '/channels': DeploymentsChannelsActions,
    '/voice': DeploymentsVoiceActions,
  },
}
