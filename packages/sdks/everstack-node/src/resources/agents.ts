/**
 * Agents resource
 *
 * Provides typed access to agent, session, sandbox, deployment,
 * trigger, and integration APIs.
 */

import type { Client } from "@connectrpc/connect";
import { AgentsService } from "@everstack/proto/everstack/agents/v1/agents_service_pb.js";

import { fromConnectError } from "../errors.js";

type AgentsClient = Client<typeof AgentsService>;

type MethodInput<K extends keyof AgentsClient> = Parameters<AgentsClient[K]>[0];
type MethodOptions<K extends keyof AgentsClient> = Parameters<
  AgentsClient[K]
>[1];
type MethodOutput<K extends keyof AgentsClient> = Awaited<
  ReturnType<AgentsClient[K]>
>;

/**
 * Agents resource
 */
export class Agents {
  /** Raw generated Connect client for advanced usage */
  readonly raw: AgentsClient;

  /** Agent definitions (CRUD + import/export) */
  readonly definitions = {
    create: (
      request: MethodInput<"createAgent">,
      options?: MethodOptions<"createAgent">,
    ) => this.create(request, options),
    get: (
      request: MethodInput<"getAgent">,
      options?: MethodOptions<"getAgent">,
    ) => this.get(request, options),
    list: (
      request: MethodInput<"listAgents">,
      options?: MethodOptions<"listAgents">,
    ) => this.list(request, options),
    update: (
      request: MethodInput<"updateAgent">,
      options?: MethodOptions<"updateAgent">,
    ) => this.update(request, options),
    delete: (
      request: MethodInput<"deleteAgent">,
      options?: MethodOptions<"deleteAgent">,
    ) => this.delete(request, options),
    importFromOpencode: (
      request: MethodInput<"importAgentFromOpencode">,
      options?: MethodOptions<"importAgentFromOpencode">,
    ) => this.importFromOpencode(request, options),
    exportToOpencode: (
      request: MethodInput<"exportAgentToOpencode">,
      options?: MethodOptions<"exportAgentToOpencode">,
    ) => this.exportToOpencode(request, options),
  };

  /** Session lifecycle and turn execution */
  readonly sessions = {
    create: (
      request: MethodInput<"createSession">,
      options?: MethodOptions<"createSession">,
    ) => this.createSession(request, options),
    get: (
      request: MethodInput<"getSession">,
      options?: MethodOptions<"getSession">,
    ) => this.getSession(request, options),
    list: (
      request: MethodInput<"listSessions">,
      options?: MethodOptions<"listSessions">,
    ) => this.listSessions(request, options),
    runTurn: (
      request: MethodInput<"runTurn">,
      options?: MethodOptions<"runTurn">,
    ) => this.runTurn(request, options),
    runTurnStream: (
      request: MethodInput<"runTurnStream">,
      options?: MethodOptions<"runTurnStream">,
    ) => this.runTurnStream(request, options),
    steer: (
      request: MethodInput<"steerSession">,
      options?: MethodOptions<"steerSession">,
    ) => this.steerSession(request, options),
    cancel: (
      request: MethodInput<"cancelSession">,
      options?: MethodOptions<"cancelSession">,
    ) => this.cancelSession(request, options),
    complete: (
      request: MethodInput<"completeSession">,
      options?: MethodOptions<"completeSession">,
    ) => this.completeSession(request, options),
  };

  /** Human-in-the-loop reviews */
  readonly reviews = {
    submit: (
      request: MethodInput<"submitReview">,
      options?: MethodOptions<"submitReview">,
    ) => this.submitReview(request, options),
    get: (
      request: MethodInput<"getReview">,
      options?: MethodOptions<"getReview">,
    ) => this.getReview(request, options),
    list: (
      request: MethodInput<"listReviews">,
      options?: MethodOptions<"listReviews">,
    ) => this.listReviews(request, options),
  };

  /** Sandbox operations */
  readonly sandboxes = {
    create: (
      request: MethodInput<"createSandbox">,
      options?: MethodOptions<"createSandbox">,
    ) => this.createSandbox(request, options),
    getOverview: (
      request: MethodInput<"getSandboxOverview">,
      options?: MethodOptions<"getSandboxOverview">,
    ) => this.getSandboxOverview(request, options),
    listInstances: (
      request: MethodInput<"listSandboxInstances">,
      options?: MethodOptions<"listSandboxInstances">,
    ) => this.listSandboxInstances(request, options),
    getInstance: (
      request: MethodInput<"getSandboxInstance">,
      options?: MethodOptions<"getSandboxInstance">,
    ) => this.getSandboxInstance(request, options),
    destroy: (
      request: MethodInput<"destroySandbox">,
      options?: MethodOptions<"destroySandbox">,
    ) => this.destroySandbox(request, options),
    listExecutions: (
      request: MethodInput<"listSandboxExecutions">,
      options?: MethodOptions<"listSandboxExecutions">,
    ) => this.listSandboxExecutions(request, options),
    getStats: (
      request: MethodInput<"getSandboxStats">,
      options?: MethodOptions<"getSandboxStats">,
    ) => this.getSandboxStats(request, options),
    recreate: (
      request: MethodInput<"recreateSandbox">,
      options?: MethodOptions<"recreateSandbox">,
    ) => this.recreateSandbox(request, options),
    listTemplates: (
      request: MethodInput<"listSandboxTemplates">,
      options?: MethodOptions<"listSandboxTemplates">,
    ) => this.listSandboxTemplates(request, options),
    getTemplate: (
      request: MethodInput<"getSandboxTemplate">,
      options?: MethodOptions<"getSandboxTemplate">,
    ) => this.getSandboxTemplate(request, options),
    listEvents: (
      request: MethodInput<"listSandboxEvents">,
      options?: MethodOptions<"listSandboxEvents">,
    ) => this.listSandboxEvents(request, options),
    getSpawnTree: (
      request: MethodInput<"getSpawnTree">,
      options?: MethodOptions<"getSpawnTree">,
    ) => this.getSpawnTree(request, options),
    listSpawnNodes: (
      request: MethodInput<"listSpawnNodes">,
      options?: MethodOptions<"listSpawnNodes">,
    ) => this.listSpawnNodes(request, options),
    exposePort: (
      request: MethodInput<"exposePort">,
      options?: MethodOptions<"exposePort">,
    ) => this.exposePort(request, options),
    unexposePort: (
      request: MethodInput<"unexposePort">,
      options?: MethodOptions<"unexposePort">,
    ) => this.unexposePort(request, options),
    listExposedPorts: (
      request: MethodInput<"listExposedPorts">,
      options?: MethodOptions<"listExposedPorts">,
    ) => this.listExposedPorts(request, options),
    detectListeningPorts: (
      request: MethodInput<"detectListeningPorts">,
      options?: MethodOptions<"detectListeningPorts">,
    ) => this.detectListeningPorts(request, options),
    stop: (
      request: MethodInput<"stopSandbox">,
      options?: MethodOptions<"stopSandbox">,
    ) => this.stopSandbox(request, options),
    revive: (
      request: MethodInput<"reviveSandbox">,
      options?: MethodOptions<"reviveSandbox">,
    ) => this.reviveSandbox(request, options),
    terminate: (
      request: MethodInput<"terminateSandbox">,
      options?: MethodOptions<"terminateSandbox">,
    ) => this.terminateSandbox(request, options),
  };

  readonly crons = {
    create: (
      request: MethodInput<"createCron">,
      options?: MethodOptions<"createCron">,
    ) => this.createCron(request, options),
    update: (
      request: MethodInput<"updateCron">,
      options?: MethodOptions<"updateCron">,
    ) => this.updateCron(request, options),
    delete: (
      request: MethodInput<"deleteCron">,
      options?: MethodOptions<"deleteCron">,
    ) => this.deleteCron(request, options),
    list: (
      request: MethodInput<"listCrons">,
      options?: MethodOptions<"listCrons">,
    ) => this.listCrons(request, options),
  };

  readonly webhooks = {
    create: (
      request: MethodInput<"createWebhook">,
      options?: MethodOptions<"createWebhook">,
    ) => this.createWebhook(request, options),
    delete: (
      request: MethodInput<"deleteWebhook">,
      options?: MethodOptions<"deleteWebhook">,
    ) => this.deleteWebhook(request, options),
    list: (
      request: MethodInput<"listWebhooks">,
      options?: MethodOptions<"listWebhooks">,
    ) => this.listWebhooks(request, options),
    listTriggerHistory: (
      request: MethodInput<"listTriggers">,
      options?: MethodOptions<"listTriggers">,
    ) => this.listTriggers(request, options),
  };

  readonly integrations = {
    github: {
      listInstallations: (
        request: MethodInput<"listGitHubInstallations">,
        options?: MethodOptions<"listGitHubInstallations">,
      ) => this.listGitHubInstallations(request, options),
      removeInstallation: (
        request: MethodInput<"removeGitHubInstallation">,
        options?: MethodOptions<"removeGitHubInstallation">,
      ) => this.removeGitHubInstallation(request, options),
      linkInstallation: (
        request: MethodInput<"linkGitHubInstallation">,
        options?: MethodOptions<"linkGitHubInstallation">,
      ) => this.linkGitHubInstallation(request, options),
      listRepositories: (
        request: MethodInput<"listGitHubRepositories">,
        options?: MethodOptions<"listGitHubRepositories">,
      ) => this.listGitHubRepositories(request, options),
      listBranches: (
        request: MethodInput<"listGitHubBranches">,
        options?: MethodOptions<"listGitHubBranches">,
      ) => this.listGitHubBranches(request, options),
    },
  };

  readonly ssh = {
    addKey: (
      request: MethodInput<"addSSHKey">,
      options?: MethodOptions<"addSSHKey">,
    ) => this.addSSHKey(request, options),
    listKeys: (
      request: MethodInput<"listSSHKeys">,
      options?: MethodOptions<"listSSHKeys">,
    ) => this.listSSHKeys(request, options),
    deleteKey: (
      request: MethodInput<"deleteSSHKey">,
      options?: MethodOptions<"deleteSSHKey">,
    ) => this.deleteSSHKey(request, options),
    grantSandboxAccess: (
      request: MethodInput<"grantSandboxSSHAccess">,
      options?: MethodOptions<"grantSandboxSSHAccess">,
    ) => this.grantSandboxSSHAccess(request, options),
    revokeSandboxAccess: (
      request: MethodInput<"revokeSandboxSSHAccess">,
      options?: MethodOptions<"revokeSandboxSSHAccess">,
    ) => this.revokeSandboxSSHAccess(request, options),
    getSandboxInfo: (
      request: MethodInput<"getSandboxSSHInfo">,
      options?: MethodOptions<"getSandboxSSHInfo">,
    ) => this.getSandboxSSHInfo(request, options),
  };

  readonly memories = {
    setupBackend: (
      request: MethodInput<"setupMemory">,
      options?: MethodOptions<"setupMemory">,
    ) => this.setupMemory(request, options),
    list: (
      request: MethodInput<"listAgentMemories">,
      options?: MethodOptions<"listAgentMemories">,
    ) => this.listAgentMemories(request, options),
    create: (
      request: MethodInput<"createAgentMemory">,
      options?: MethodOptions<"createAgentMemory">,
    ) => this.createAgentMemory(request, options),
    update: (
      request: MethodInput<"updateAgentMemory">,
      options?: MethodOptions<"updateAgentMemory">,
    ) => this.updateAgentMemory(request, options),
    deactivate: (
      request: MethodInput<"deactivateAgentMemory">,
      options?: MethodOptions<"deactivateAgentMemory">,
    ) => this.deactivateAgentMemory(request, options),
    delete: (
      request: MethodInput<"deleteAgentMemory">,
      options?: MethodOptions<"deleteAgentMemory">,
    ) => this.deleteAgentMemory(request, options),
  };

  readonly deployments = {
    create: (
      request: MethodInput<"deployAgent">,
      options?: MethodOptions<"deployAgent">,
    ) => this.deployAgent(request, options),
    list: (
      request: MethodInput<"listDeployments">,
      options?: MethodOptions<"listDeployments">,
    ) => this.listDeployments(request, options),
    get: (
      request: MethodInput<"getDeployment">,
      options?: MethodOptions<"getDeployment">,
    ) => this.getDeployment(request, options),
    update: (
      request: MethodInput<"updateDeployment">,
      options?: MethodOptions<"updateDeployment">,
    ) => this.updateDeployment(request, options),
    createKey: (
      request: MethodInput<"createDeploymentKey">,
      options?: MethodOptions<"createDeploymentKey">,
    ) => this.createDeploymentKey(request, options),
    listKeys: (
      request: MethodInput<"listDeploymentKeys">,
      options?: MethodOptions<"listDeploymentKeys">,
    ) => this.listDeploymentKeys(request, options),
    revokeKey: (
      request: MethodInput<"revokeDeploymentKey">,
      options?: MethodOptions<"revokeDeploymentKey">,
    ) => this.revokeDeploymentKey(request, options),
    listInvocations: (
      request: MethodInput<"listDeploymentInvocations">,
      options?: MethodOptions<"listDeploymentInvocations">,
    ) => this.listDeploymentInvocations(request, options),
  };

  readonly triggers = {
    create: (
      request: MethodInput<"createAgentTrigger">,
      options?: MethodOptions<"createAgentTrigger">,
    ) => this.createAgentTrigger(request, options),
    list: (
      request: MethodInput<"listAgentTriggers">,
      options?: MethodOptions<"listAgentTriggers">,
    ) => this.listAgentTriggers(request, options),
    get: (
      request: MethodInput<"getAgentTrigger">,
      options?: MethodOptions<"getAgentTrigger">,
    ) => this.getAgentTrigger(request, options),
    update: (
      request: MethodInput<"updateAgentTrigger">,
      options?: MethodOptions<"updateAgentTrigger">,
    ) => this.updateAgentTrigger(request, options),
    delete: (
      request: MethodInput<"deleteAgentTrigger">,
      options?: MethodOptions<"deleteAgentTrigger">,
    ) => this.deleteAgentTrigger(request, options),
    test: (
      request: MethodInput<"testAgentTrigger">,
      options?: MethodOptions<"testAgentTrigger">,
    ) => this.testAgentTrigger(request, options),
    listExecutions: (
      request: MethodInput<"listAgentTriggerExecutions">,
      options?: MethodOptions<"listAgentTriggerExecutions">,
    ) => this.listAgentTriggerExecutions(request, options),
  };

  readonly lifecycle = {
    provision: (
      request: MethodInput<"provisionAgent">,
      options?: MethodOptions<"provisionAgent">,
    ) => this.provisionAgent(request, options),
    sleep: (
      request: MethodInput<"sleepAgent">,
      options?: MethodOptions<"sleepAgent">,
    ) => this.sleepAgent(request, options),
    wake: (
      request: MethodInput<"wakeAgent">,
      options?: MethodOptions<"wakeAgent">,
    ) => this.wakeAgent(request, options),
  };

  readonly links = {
    create: (
      request: MethodInput<"createAgentLink">,
      options?: MethodOptions<"createAgentLink">,
    ) => this.createAgentLink(request, options),
    list: (
      request: MethodInput<"listAgentLinks">,
      options?: MethodOptions<"listAgentLinks">,
    ) => this.listAgentLinks(request, options),
    delete: (
      request: MethodInput<"deleteAgentLink">,
      options?: MethodOptions<"deleteAgentLink">,
    ) => this.deleteAgentLink(request, options),
  };

  readonly channels = {
    bind: (
      request: MethodInput<"bindAgentChannel">,
      options?: MethodOptions<"bindAgentChannel">,
    ) => this.bindAgentChannel(request, options),
    unbind: (
      request: MethodInput<"unbindAgentChannel">,
      options?: MethodOptions<"unbindAgentChannel">,
    ) => this.unbindAgentChannel(request, options),
    list: (
      request: MethodInput<"listAgentChannelBindings">,
      options?: MethodOptions<"listAgentChannelBindings">,
    ) => this.listAgentChannelBindings(request, options),
  };

  /** @internal */
  constructor(client: AgentsClient) {
    this.raw = client;
  }

  private async _call<K extends keyof AgentsClient>(
    method: K,
    request: MethodInput<K>,
    options?: MethodOptions<K>,
  ): Promise<MethodOutput<K>> {
    try {
      const fn = this.raw[method] as (
        req: MethodInput<K>,
        opt?: MethodOptions<K>,
      ) => Promise<MethodOutput<K>>;
      return await fn(request, options);
    } catch (error) {
      throw fromConnectError(error);
    }
  }

  // Agent CRUD
  create(
    request: MethodInput<"createAgent">,
    options?: MethodOptions<"createAgent">,
  ): Promise<MethodOutput<"createAgent">> {
    return this._call("createAgent", request, options);
  }

  get(
    request: MethodInput<"getAgent">,
    options?: MethodOptions<"getAgent">,
  ): Promise<MethodOutput<"getAgent">> {
    return this._call("getAgent", request, options);
  }

  list(
    request: MethodInput<"listAgents">,
    options?: MethodOptions<"listAgents">,
  ): Promise<MethodOutput<"listAgents">> {
    return this._call("listAgents", request, options);
  }

  update(
    request: MethodInput<"updateAgent">,
    options?: MethodOptions<"updateAgent">,
  ): Promise<MethodOutput<"updateAgent">> {
    return this._call("updateAgent", request, options);
  }

  delete(
    request: MethodInput<"deleteAgent">,
    options?: MethodOptions<"deleteAgent">,
  ): Promise<MethodOutput<"deleteAgent">> {
    return this._call("deleteAgent", request, options);
  }

  importFromOpencode(
    request: MethodInput<"importAgentFromOpencode">,
    options?: MethodOptions<"importAgentFromOpencode">,
  ): Promise<MethodOutput<"importAgentFromOpencode">> {
    return this._call("importAgentFromOpencode", request, options);
  }

  exportToOpencode(
    request: MethodInput<"exportAgentToOpencode">,
    options?: MethodOptions<"exportAgentToOpencode">,
  ): Promise<MethodOutput<"exportAgentToOpencode">> {
    return this._call("exportAgentToOpencode", request, options);
  }

  // Sessions and runtime
  createSession(
    request: MethodInput<"createSession">,
    options?: MethodOptions<"createSession">,
  ): Promise<MethodOutput<"createSession">> {
    return this._call("createSession", request, options);
  }

  getSession(
    request: MethodInput<"getSession">,
    options?: MethodOptions<"getSession">,
  ): Promise<MethodOutput<"getSession">> {
    return this._call("getSession", request, options);
  }

  listSessions(
    request: MethodInput<"listSessions">,
    options?: MethodOptions<"listSessions">,
  ): Promise<MethodOutput<"listSessions">> {
    return this._call("listSessions", request, options);
  }

  runTurn(
    request: MethodInput<"runTurn">,
    options?: MethodOptions<"runTurn">,
  ): Promise<MethodOutput<"runTurn">> {
    return this._call("runTurn", request, options);
  }

  runTurnStream(
    request: MethodInput<"runTurnStream">,
    options?: MethodOptions<"runTurnStream">,
  ): Promise<MethodOutput<"runTurnStream">> {
    return this._call("runTurnStream", request, options);
  }

  steerSession(
    request: MethodInput<"steerSession">,
    options?: MethodOptions<"steerSession">,
  ): Promise<MethodOutput<"steerSession">> {
    return this._call("steerSession", request, options);
  }

  cancelSession(
    request: MethodInput<"cancelSession">,
    options?: MethodOptions<"cancelSession">,
  ): Promise<MethodOutput<"cancelSession">> {
    return this._call("cancelSession", request, options);
  }

  completeSession(
    request: MethodInput<"completeSession">,
    options?: MethodOptions<"completeSession">,
  ): Promise<MethodOutput<"completeSession">> {
    return this._call("completeSession", request, options);
  }

  // Reviews (HITL)
  submitReview(
    request: MethodInput<"submitReview">,
    options?: MethodOptions<"submitReview">,
  ): Promise<MethodOutput<"submitReview">> {
    return this._call("submitReview", request, options);
  }

  getReview(
    request: MethodInput<"getReview">,
    options?: MethodOptions<"getReview">,
  ): Promise<MethodOutput<"getReview">> {
    return this._call("getReview", request, options);
  }

  listReviews(
    request: MethodInput<"listReviews">,
    options?: MethodOptions<"listReviews">,
  ): Promise<MethodOutput<"listReviews">> {
    return this._call("listReviews", request, options);
  }

  // Sandboxes
  createSandbox(
    request: MethodInput<"createSandbox">,
    options?: MethodOptions<"createSandbox">,
  ): Promise<MethodOutput<"createSandbox">> {
    return this._call("createSandbox", request, options);
  }

  getSandboxOverview(
    request: MethodInput<"getSandboxOverview">,
    options?: MethodOptions<"getSandboxOverview">,
  ): Promise<MethodOutput<"getSandboxOverview">> {
    return this._call("getSandboxOverview", request, options);
  }

  listSandboxInstances(
    request: MethodInput<"listSandboxInstances">,
    options?: MethodOptions<"listSandboxInstances">,
  ): Promise<MethodOutput<"listSandboxInstances">> {
    return this._call("listSandboxInstances", request, options);
  }

  getSandboxInstance(
    request: MethodInput<"getSandboxInstance">,
    options?: MethodOptions<"getSandboxInstance">,
  ): Promise<MethodOutput<"getSandboxInstance">> {
    return this._call("getSandboxInstance", request, options);
  }

  destroySandbox(
    request: MethodInput<"destroySandbox">,
    options?: MethodOptions<"destroySandbox">,
  ): Promise<MethodOutput<"destroySandbox">> {
    return this._call("destroySandbox", request, options);
  }

  listSandboxExecutions(
    request: MethodInput<"listSandboxExecutions">,
    options?: MethodOptions<"listSandboxExecutions">,
  ): Promise<MethodOutput<"listSandboxExecutions">> {
    return this._call("listSandboxExecutions", request, options);
  }

  getSandboxStats(
    request: MethodInput<"getSandboxStats">,
    options?: MethodOptions<"getSandboxStats">,
  ): Promise<MethodOutput<"getSandboxStats">> {
    return this._call("getSandboxStats", request, options);
  }

  recreateSandbox(
    request: MethodInput<"recreateSandbox">,
    options?: MethodOptions<"recreateSandbox">,
  ): Promise<MethodOutput<"recreateSandbox">> {
    return this._call("recreateSandbox", request, options);
  }

  listSandboxTemplates(
    request: MethodInput<"listSandboxTemplates">,
    options?: MethodOptions<"listSandboxTemplates">,
  ): Promise<MethodOutput<"listSandboxTemplates">> {
    return this._call("listSandboxTemplates", request, options);
  }

  getSandboxTemplate(
    request: MethodInput<"getSandboxTemplate">,
    options?: MethodOptions<"getSandboxTemplate">,
  ): Promise<MethodOutput<"getSandboxTemplate">> {
    return this._call("getSandboxTemplate", request, options);
  }

  listSandboxEvents(
    request: MethodInput<"listSandboxEvents">,
    options?: MethodOptions<"listSandboxEvents">,
  ): Promise<MethodOutput<"listSandboxEvents">> {
    return this._call("listSandboxEvents", request, options);
  }

  getSpawnTree(
    request: MethodInput<"getSpawnTree">,
    options?: MethodOptions<"getSpawnTree">,
  ): Promise<MethodOutput<"getSpawnTree">> {
    return this._call("getSpawnTree", request, options);
  }

  listSpawnNodes(
    request: MethodInput<"listSpawnNodes">,
    options?: MethodOptions<"listSpawnNodes">,
  ): Promise<MethodOutput<"listSpawnNodes">> {
    return this._call("listSpawnNodes", request, options);
  }

  exposePort(
    request: MethodInput<"exposePort">,
    options?: MethodOptions<"exposePort">,
  ): Promise<MethodOutput<"exposePort">> {
    return this._call("exposePort", request, options);
  }

  unexposePort(
    request: MethodInput<"unexposePort">,
    options?: MethodOptions<"unexposePort">,
  ): Promise<MethodOutput<"unexposePort">> {
    return this._call("unexposePort", request, options);
  }

  listExposedPorts(
    request: MethodInput<"listExposedPorts">,
    options?: MethodOptions<"listExposedPorts">,
  ): Promise<MethodOutput<"listExposedPorts">> {
    return this._call("listExposedPorts", request, options);
  }

  detectListeningPorts(
    request: MethodInput<"detectListeningPorts">,
    options?: MethodOptions<"detectListeningPorts">,
  ): Promise<MethodOutput<"detectListeningPorts">> {
    return this._call("detectListeningPorts", request, options);
  }

  stopSandbox(
    request: MethodInput<"stopSandbox">,
    options?: MethodOptions<"stopSandbox">,
  ): Promise<MethodOutput<"stopSandbox">> {
    return this._call("stopSandbox", request, options);
  }

  reviveSandbox(
    request: MethodInput<"reviveSandbox">,
    options?: MethodOptions<"reviveSandbox">,
  ): Promise<MethodOutput<"reviveSandbox">> {
    return this._call("reviveSandbox", request, options);
  }

  terminateSandbox(
    request: MethodInput<"terminateSandbox">,
    options?: MethodOptions<"terminateSandbox">,
  ): Promise<MethodOutput<"terminateSandbox">> {
    return this._call("terminateSandbox", request, options);
  }

  // Sandbox cron/webhook/trigger automation
  createCron(
    request: MethodInput<"createCron">,
    options?: MethodOptions<"createCron">,
  ): Promise<MethodOutput<"createCron">> {
    return this._call("createCron", request, options);
  }

  updateCron(
    request: MethodInput<"updateCron">,
    options?: MethodOptions<"updateCron">,
  ): Promise<MethodOutput<"updateCron">> {
    return this._call("updateCron", request, options);
  }

  deleteCron(
    request: MethodInput<"deleteCron">,
    options?: MethodOptions<"deleteCron">,
  ): Promise<MethodOutput<"deleteCron">> {
    return this._call("deleteCron", request, options);
  }

  listCrons(
    request: MethodInput<"listCrons">,
    options?: MethodOptions<"listCrons">,
  ): Promise<MethodOutput<"listCrons">> {
    return this._call("listCrons", request, options);
  }

  createWebhook(
    request: MethodInput<"createWebhook">,
    options?: MethodOptions<"createWebhook">,
  ): Promise<MethodOutput<"createWebhook">> {
    return this._call("createWebhook", request, options);
  }

  deleteWebhook(
    request: MethodInput<"deleteWebhook">,
    options?: MethodOptions<"deleteWebhook">,
  ): Promise<MethodOutput<"deleteWebhook">> {
    return this._call("deleteWebhook", request, options);
  }

  listWebhooks(
    request: MethodInput<"listWebhooks">,
    options?: MethodOptions<"listWebhooks">,
  ): Promise<MethodOutput<"listWebhooks">> {
    return this._call("listWebhooks", request, options);
  }

  listTriggers(
    request: MethodInput<"listTriggers">,
    options?: MethodOptions<"listTriggers">,
  ): Promise<MethodOutput<"listTriggers">> {
    return this._call("listTriggers", request, options);
  }

  // Agent memory backend setup + persistent memories
  setupMemory(
    request: MethodInput<"setupMemory">,
    options?: MethodOptions<"setupMemory">,
  ): Promise<MethodOutput<"setupMemory">> {
    return this._call("setupMemory", request, options);
  }

  listAgentMemories(
    request: MethodInput<"listAgentMemories">,
    options?: MethodOptions<"listAgentMemories">,
  ): Promise<MethodOutput<"listAgentMemories">> {
    return this._call("listAgentMemories", request, options);
  }

  createAgentMemory(
    request: MethodInput<"createAgentMemory">,
    options?: MethodOptions<"createAgentMemory">,
  ): Promise<MethodOutput<"createAgentMemory">> {
    return this._call("createAgentMemory", request, options);
  }

  updateAgentMemory(
    request: MethodInput<"updateAgentMemory">,
    options?: MethodOptions<"updateAgentMemory">,
  ): Promise<MethodOutput<"updateAgentMemory">> {
    return this._call("updateAgentMemory", request, options);
  }

  deactivateAgentMemory(
    request: MethodInput<"deactivateAgentMemory">,
    options?: MethodOptions<"deactivateAgentMemory">,
  ): Promise<MethodOutput<"deactivateAgentMemory">> {
    return this._call("deactivateAgentMemory", request, options);
  }

  deleteAgentMemory(
    request: MethodInput<"deleteAgentMemory">,
    options?: MethodOptions<"deleteAgentMemory">,
  ): Promise<MethodOutput<"deleteAgentMemory">> {
    return this._call("deleteAgentMemory", request, options);
  }

  // GitHub integration
  listGitHubInstallations(
    request: MethodInput<"listGitHubInstallations">,
    options?: MethodOptions<"listGitHubInstallations">,
  ): Promise<MethodOutput<"listGitHubInstallations">> {
    return this._call("listGitHubInstallations", request, options);
  }

  removeGitHubInstallation(
    request: MethodInput<"removeGitHubInstallation">,
    options?: MethodOptions<"removeGitHubInstallation">,
  ): Promise<MethodOutput<"removeGitHubInstallation">> {
    return this._call("removeGitHubInstallation", request, options);
  }

  linkGitHubInstallation(
    request: MethodInput<"linkGitHubInstallation">,
    options?: MethodOptions<"linkGitHubInstallation">,
  ): Promise<MethodOutput<"linkGitHubInstallation">> {
    return this._call("linkGitHubInstallation", request, options);
  }

  listGitHubRepositories(
    request: MethodInput<"listGitHubRepositories">,
    options?: MethodOptions<"listGitHubRepositories">,
  ): Promise<MethodOutput<"listGitHubRepositories">> {
    return this._call("listGitHubRepositories", request, options);
  }

  listGitHubBranches(
    request: MethodInput<"listGitHubBranches">,
    options?: MethodOptions<"listGitHubBranches">,
  ): Promise<MethodOutput<"listGitHubBranches">> {
    return this._call("listGitHubBranches", request, options);
  }

  // SSH
  addSSHKey(
    request: MethodInput<"addSSHKey">,
    options?: MethodOptions<"addSSHKey">,
  ): Promise<MethodOutput<"addSSHKey">> {
    return this._call("addSSHKey", request, options);
  }

  listSSHKeys(
    request: MethodInput<"listSSHKeys">,
    options?: MethodOptions<"listSSHKeys">,
  ): Promise<MethodOutput<"listSSHKeys">> {
    return this._call("listSSHKeys", request, options);
  }

  deleteSSHKey(
    request: MethodInput<"deleteSSHKey">,
    options?: MethodOptions<"deleteSSHKey">,
  ): Promise<MethodOutput<"deleteSSHKey">> {
    return this._call("deleteSSHKey", request, options);
  }

  grantSandboxSSHAccess(
    request: MethodInput<"grantSandboxSSHAccess">,
    options?: MethodOptions<"grantSandboxSSHAccess">,
  ): Promise<MethodOutput<"grantSandboxSSHAccess">> {
    return this._call("grantSandboxSSHAccess", request, options);
  }

  revokeSandboxSSHAccess(
    request: MethodInput<"revokeSandboxSSHAccess">,
    options?: MethodOptions<"revokeSandboxSSHAccess">,
  ): Promise<MethodOutput<"revokeSandboxSSHAccess">> {
    return this._call("revokeSandboxSSHAccess", request, options);
  }

  getSandboxSSHInfo(
    request: MethodInput<"getSandboxSSHInfo">,
    options?: MethodOptions<"getSandboxSSHInfo">,
  ): Promise<MethodOutput<"getSandboxSSHInfo">> {
    return this._call("getSandboxSSHInfo", request, options);
  }

  // Deployments
  deployAgent(
    request: MethodInput<"deployAgent">,
    options?: MethodOptions<"deployAgent">,
  ): Promise<MethodOutput<"deployAgent">> {
    return this._call("deployAgent", request, options);
  }

  listDeployments(
    request: MethodInput<"listDeployments">,
    options?: MethodOptions<"listDeployments">,
  ): Promise<MethodOutput<"listDeployments">> {
    return this._call("listDeployments", request, options);
  }

  getDeployment(
    request: MethodInput<"getDeployment">,
    options?: MethodOptions<"getDeployment">,
  ): Promise<MethodOutput<"getDeployment">> {
    return this._call("getDeployment", request, options);
  }

  updateDeployment(
    request: MethodInput<"updateDeployment">,
    options?: MethodOptions<"updateDeployment">,
  ): Promise<MethodOutput<"updateDeployment">> {
    return this._call("updateDeployment", request, options);
  }

  createDeploymentKey(
    request: MethodInput<"createDeploymentKey">,
    options?: MethodOptions<"createDeploymentKey">,
  ): Promise<MethodOutput<"createDeploymentKey">> {
    return this._call("createDeploymentKey", request, options);
  }

  listDeploymentKeys(
    request: MethodInput<"listDeploymentKeys">,
    options?: MethodOptions<"listDeploymentKeys">,
  ): Promise<MethodOutput<"listDeploymentKeys">> {
    return this._call("listDeploymentKeys", request, options);
  }

  revokeDeploymentKey(
    request: MethodInput<"revokeDeploymentKey">,
    options?: MethodOptions<"revokeDeploymentKey">,
  ): Promise<MethodOutput<"revokeDeploymentKey">> {
    return this._call("revokeDeploymentKey", request, options);
  }

  listDeploymentInvocations(
    request: MethodInput<"listDeploymentInvocations">,
    options?: MethodOptions<"listDeploymentInvocations">,
  ): Promise<MethodOutput<"listDeploymentInvocations">> {
    return this._call("listDeploymentInvocations", request, options);
  }

  // Agent triggers
  createAgentTrigger(
    request: MethodInput<"createAgentTrigger">,
    options?: MethodOptions<"createAgentTrigger">,
  ): Promise<MethodOutput<"createAgentTrigger">> {
    return this._call("createAgentTrigger", request, options);
  }

  listAgentTriggers(
    request: MethodInput<"listAgentTriggers">,
    options?: MethodOptions<"listAgentTriggers">,
  ): Promise<MethodOutput<"listAgentTriggers">> {
    return this._call("listAgentTriggers", request, options);
  }

  getAgentTrigger(
    request: MethodInput<"getAgentTrigger">,
    options?: MethodOptions<"getAgentTrigger">,
  ): Promise<MethodOutput<"getAgentTrigger">> {
    return this._call("getAgentTrigger", request, options);
  }

  updateAgentTrigger(
    request: MethodInput<"updateAgentTrigger">,
    options?: MethodOptions<"updateAgentTrigger">,
  ): Promise<MethodOutput<"updateAgentTrigger">> {
    return this._call("updateAgentTrigger", request, options);
  }

  deleteAgentTrigger(
    request: MethodInput<"deleteAgentTrigger">,
    options?: MethodOptions<"deleteAgentTrigger">,
  ): Promise<MethodOutput<"deleteAgentTrigger">> {
    return this._call("deleteAgentTrigger", request, options);
  }

  testAgentTrigger(
    request: MethodInput<"testAgentTrigger">,
    options?: MethodOptions<"testAgentTrigger">,
  ): Promise<MethodOutput<"testAgentTrigger">> {
    return this._call("testAgentTrigger", request, options);
  }

  listAgentTriggerExecutions(
    request: MethodInput<"listAgentTriggerExecutions">,
    options?: MethodOptions<"listAgentTriggerExecutions">,
  ): Promise<MethodOutput<"listAgentTriggerExecutions">> {
    return this._call("listAgentTriggerExecutions", request, options);
  }

  // Persistent lifecycle
  provisionAgent(
    request: MethodInput<"provisionAgent">,
    options?: MethodOptions<"provisionAgent">,
  ): Promise<MethodOutput<"provisionAgent">> {
    return this._call("provisionAgent", request, options);
  }

  sleepAgent(
    request: MethodInput<"sleepAgent">,
    options?: MethodOptions<"sleepAgent">,
  ): Promise<MethodOutput<"sleepAgent">> {
    return this._call("sleepAgent", request, options);
  }

  wakeAgent(
    request: MethodInput<"wakeAgent">,
    options?: MethodOptions<"wakeAgent">,
  ): Promise<MethodOutput<"wakeAgent">> {
    return this._call("wakeAgent", request, options);
  }

  // Agent links
  createAgentLink(
    request: MethodInput<"createAgentLink">,
    options?: MethodOptions<"createAgentLink">,
  ): Promise<MethodOutput<"createAgentLink">> {
    return this._call("createAgentLink", request, options);
  }

  listAgentLinks(
    request: MethodInput<"listAgentLinks">,
    options?: MethodOptions<"listAgentLinks">,
  ): Promise<MethodOutput<"listAgentLinks">> {
    return this._call("listAgentLinks", request, options);
  }

  deleteAgentLink(
    request: MethodInput<"deleteAgentLink">,
    options?: MethodOptions<"deleteAgentLink">,
  ): Promise<MethodOutput<"deleteAgentLink">> {
    return this._call("deleteAgentLink", request, options);
  }

  // Agent channel bindings
  bindAgentChannel(
    request: MethodInput<"bindAgentChannel">,
    options?: MethodOptions<"bindAgentChannel">,
  ): Promise<MethodOutput<"bindAgentChannel">> {
    return this._call("bindAgentChannel", request, options);
  }

  unbindAgentChannel(
    request: MethodInput<"unbindAgentChannel">,
    options?: MethodOptions<"unbindAgentChannel">,
  ): Promise<MethodOutput<"unbindAgentChannel">> {
    return this._call("unbindAgentChannel", request, options);
  }

  listAgentChannelBindings(
    request: MethodInput<"listAgentChannelBindings">,
    options?: MethodOptions<"listAgentChannelBindings">,
  ): Promise<MethodOutput<"listAgentChannelBindings">> {
    return this._call("listAgentChannelBindings", request, options);
  }
}
