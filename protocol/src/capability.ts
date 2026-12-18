import { z } from 'zod';

import {
  ExecutionMode,
  jsonValueSchema,
  nonNegativeIntegerSchema,
  protocolIdentitySchema,
  resourceScopeSchema,
} from './common.ts';
import { registerCanonicalClosedJSONSchema } from './json_schema.ts';
import { schemaWithNullAsAbsent } from './null_as_absent.ts';

const nonBlankStringSchema = z.string().trim().min(1);
const unpaddedStringSchema = z.string().min(1).refine(value => value === value.trim(), {
  message: 'value must not have surrounding whitespace',
});

const strictObjectJsonSchema = registerCanonicalClosedJSONSchema(
  z.looseObject({
    type: z.literal('object'),
    additionalProperties: z.union([z.literal(false), z.record(z.string(), jsonValueSchema)]),
  }).superRefine((schema, context) => {
    if (!schemaObjectsAreClosed(schema)) {
      context.addIssue({ code: 'custom', message: 'every object schema must disable additional properties' });
    }
  }).meta({ id: 'canonical-strict-object-json-schema' }),
  'strict_object',
);

function schemaObjectsAreClosed(value: unknown): boolean {
  if (Array.isArray(value)) return value.every(schemaObjectsAreClosed);
  if (!value || typeof value !== 'object') return true;
  const entries = Object.entries(value);
  const schemaType = entries.find(([key]) => key === 'type')?.[1];
  const additionalProperties = entries.find(([key]) => key === 'additionalProperties');
  if (schemaType === 'object' && (!additionalProperties || additionalProperties[1] === true)) return false;
  return entries.every(([, child]) => schemaObjectsAreClosed(child));
}

function objectField(value: unknown, fieldName: string): unknown {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return Object.entries(value).find(([key]) => key === fieldName)?.[1];
}

function schemaRequiresEffectIdentityField(schema: unknown, fieldName: string): boolean {
  const requiredFields = objectField(schema, 'required');
  if (!Array.isArray(requiredFields) || !requiredFields.includes(fieldName)) return false;
  return schemaDefinesEffectIdentityField(schema, fieldName);
}

function schemaDefinesEffectIdentityField(schema: unknown, fieldName: string): boolean {
  const property = objectField(objectField(schema, 'properties'), fieldName);
  if (objectField(property, 'type') === 'string') return true;
  const minimumItems = objectField(property, 'minItems');
  return objectField(property, 'type') === 'array'
    && objectField(objectField(property, 'items'), 'type') === 'string'
    && typeof minimumItems === 'number'
    && Number.isInteger(minimumItems)
    && minimumItems >= 1
    && objectField(property, 'uniqueItems') === true;
}

function isJSONSchema(value: unknown): value is Parameters<typeof z.fromJSONSchema>[0] {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value);
}

function schemaAcceptsEvidenceCondition(
  schema: unknown,
  condition: z.infer<typeof evidenceConditionSchema>,
): boolean {
  const requiredFields = objectField(schema, 'required');
  const properties = objectField(schema, 'properties');
  const property = objectField(properties, condition.resultField);
  if (!Array.isArray(requiredFields) || !requiredFields.includes(condition.resultField) || !isJSONSchema(property)) {
    return false;
  }
  try {
    return z.fromJSONSchema(property).safeParse(condition.equals).success;
  } catch {
    return false;
  }
}

function schemaAcceptsEmptyObject(schema: unknown): boolean {
  if (!isJSONSchema(schema)) return false;
  try {
    return z.fromJSONSchema(schema).safeParse({}).success;
  } catch {
    return false;
  }
}

function schemaPropertiesAreSubset(inputSchema: unknown, inputIntentSchema: unknown): boolean {
  const inputProperties = objectField(inputSchema, 'properties');
  const intentProperties = objectField(inputIntentSchema, 'properties');
  if (!intentProperties || typeof intentProperties !== 'object' || Array.isArray(intentProperties)) return true;
  return Object.keys(intentProperties).every(propertyName => objectField(inputProperties, propertyName) !== undefined);
}

function descriptorRequiresInputIntentSchema(descriptor: {
  modelVisibility: CapabilityModelVisibility;
  sideEffectClass: CapabilitySideEffect;
}): boolean {
  if (descriptor.modelVisibility !== CapabilityModelVisibility.Visible) return false;
  return descriptor.sideEffectClass !== CapabilitySideEffect.Read
    && descriptor.sideEffectClass !== CapabilitySideEffect.Computation;
}

export enum CapabilityEstimatedLatency {
  Low = 'low',
  Medium = 'medium',
  High = 'high',
  Interactive = 'interactive',
}

export enum CapabilityAnsweredBy {
  Record = 'record',
  Company = 'company',
  Local = 'local',
  External = 'external',
}

export enum CapabilityModelVisibility {
  Visible = 'visible',
  Hidden = 'hidden',
}

export enum CapabilityAvailabilityState {
  Available = 'ok',
  NotAllowed = 'not_allowed',
  NotConnected = 'not_connected',
  NotReady = 'not_ready',
}

export enum CapabilitySideEffect {
  Approval = 'approval',
  Computation = 'computation',
  Connect = 'connect',
  Destructive = 'destructive',
  ExternalPublish = 'external_publish',
  ExternalSend = 'external_send',
  ExternalWrite = 'external_write',
  LocalFile = 'local_file',
  PlatformReply = 'platform_reply',
  Read = 'read',
  WorkspaceWrite = 'workspace_write',
}

export enum ToolOutcome {
  Succeeded = 'succeeded',
  Failed = 'failed',
  Denied = 'denied',
}

export enum ResourceEffectIdentity {
  ID = 'id',
  Path = 'path',
  URL = 'url',
  Singleton = 'singleton',
}

export const completionEvidenceDescriptorSchema = z.strictObject({
  mode: z.string().optional(),
  action: z.string().optional(),
  targetKind: z.string().optional(),
});

export const evidenceConditionSchema = z.strictObject({
  resultField: z.string().trim().min(1),
  equals: jsonValueSchema,
});

export const resourceEffectContractSchema = z.strictObject({
  objectType: z.string().trim().min(1),
  effect: z.string().trim().min(1),
  resultField: z.string().trim().min(1).optional(),
  effectIdentity: z.enum(ResourceEffectIdentity),
  when: evidenceConditionSchema.optional(),
});

export const resourceEffectSchema = z.strictObject({
  objectType: z.string().trim().min(1),
  effect: z.string().trim().min(1),
  id: z.string().optional(),
  path: z.string().optional(),
  url: z.string().optional(),
  visibility: z.string().optional(),
  durability: z.string().optional(),
  filename: z.string().optional(),
  contentType: z.string().optional(),
  summary: z.string().optional(),
}).refine(effect => [effect.id, effect.path, effect.url].filter(identity => identity?.trim()).length <= 1, {
  message: 'resource effect carries at most one of id, path, or url',
});

export const toolResultContractSchema = z.strictObject({
  schema: strictObjectJsonSchema,
  effects: z.array(resourceEffectContractSchema).optional(),
  evidenceCondition: evidenceConditionSchema.optional(),
}).superRefine((contract, context) => {
  const schema = schemaWithNullAsAbsent(contract.schema);
  const keys = contract.effects?.map(effect => `${effect.objectType}\u0000${effect.effect}\u0000${effect.effectIdentity}`) ?? [];
  if (new Set(keys).size !== keys.length) {
    context.addIssue({ code: 'custom', message: 'effects must be unique' });
  }
  for (const effect of contract.effects ?? []) {
    const identityIssue = effectIdentityFieldIssue(schema, effect);
    if (identityIssue) {
      context.addIssue({ code: 'custom', message: identityIssue });
    }
    if (effect.when === undefined) {
      continue;
    }
    if (!schemaAcceptsEvidenceCondition(schema, effect.when)) {
      context.addIssue({ code: 'custom', message: 'effect when condition must match a required result property' });
    }
  }
  if (contract.evidenceCondition && !schemaAcceptsEvidenceCondition(schema, contract.evidenceCondition)) {
    context.addIssue({ code: 'custom', message: 'evidenceCondition must match a required result property' });
  }
});

function effectIdentityFieldIssue(
  schema: unknown,
  effect: z.infer<typeof resourceEffectContractSchema>,
): string | undefined {
  if (effect.effectIdentity === ResourceEffectIdentity.Singleton) {
    return effect.resultField === undefined ? undefined : 'a singleton effect names no resultField';
  }
  if (effect.resultField === undefined) {
    return 'resultField is required unless the effect is a singleton';
  }
  if (effect.when === undefined && !schemaRequiresEffectIdentityField(schema, effect.resultField)) {
    return 'resultField must name a required string or nonempty unique string array property';
  }
  if (effect.when !== undefined && !schemaDefinesEffectIdentityField(schema, effect.resultField)) {
    return 'conditional effect resultField must name a string or nonempty unique string array property';
  }
  return undefined;
}

export const capabilityAvailabilitySchema = z.strictObject({
  state: z.enum(CapabilityAvailabilityState),
  reason: z.string().optional(),
});

export const capabilityIdempotencySchema = z.strictObject({
  supported: z.boolean(),
  required: z.boolean(),
  scope: z.string().trim().min(1),
});

export const recallSourceInputSchema = z.strictObject({
  query: nonBlankStringSchema.optional().describe('What the person asked, in their own words. Absent when the runtime lists what changed.'),
  candidates: z.array(nonBlankStringSchema).max(50).optional().describe(
    'Identifiers the runtime\'s own index ranked nearest the query, nearest first. The source answers those the person may read, after its own matches.',
  ),
  changedAfter: z.iso.datetime({ offset: true }).optional().describe(
    'Lists instead of matching: every fact the person may read whose changedAt is after this instant, or equal to it with an id after changedAfterID, oldest first.',
  ),
  changedAfterID: nonBlankStringSchema.optional().describe('The id of the last fact the previous listing answered, which breaks a tie at changedAfter.'),
  limit: z.int().min(1).optional().describe('The most facts to answer.'),
});

export const recallSourceResultSchema = z.strictObject({
  facts: z.array(z.strictObject({
    id: nonBlankStringSchema.describe('What the fact came from, as an identifier the source answers to.'),
    content: nonBlankStringSchema.describe('The fact in one plain sentence the agent reads beside what it remembers.'),
    validAt: z.iso.date().optional().describe('The day the fact holds from.'),
    changedAt: z.iso.datetime({ offset: true }).optional().describe('When the fact last changed. A listing answers it for every fact.'),
  })),
  frame: nonBlankStringSchema.optional().describe(
    'How a fact of this source reads when it says nothing of its own. The runtime ranks its index by how far a fact rises above it. A listing answers it.',
  ),
});

function descriptorKeepsTheRecallContract(descriptor: {
  sideEffectClass: CapabilitySideEffect;
  inputSchema: unknown;
  outputSchema: unknown;
}): boolean {
  return descriptor.sideEffectClass === CapabilitySideEffect.Read
    && canonicalJSON(descriptor.inputSchema) === canonicalJSON(z.toJSONSchema(recallSourceInputSchema))
    && canonicalJSON(descriptor.outputSchema) === canonicalJSON(z.toJSONSchema(recallSourceResultSchema));
}

function canonicalJSON(value: unknown): string {
  return JSON.stringify(value, (_key, entry: unknown) => {
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) return entry;
    return Object.fromEntries(Object.entries(entry).sort(([left], [right]) => (left < right ? -1 : left > right ? 1 : 0)));
  });
}

export const capabilityDescriptorSchema = z.strictObject({
  name: unpaddedStringSchema,
  canonicalName: unpaddedStringSchema,
  namespace: unpaddedStringSchema,
  namespaceSummary: nonBlankStringSchema.optional().describe(
    'What the namespace lets a person get done, in one sentence the host writes once for the whole namespace. The agent reads it to know what it can do beyond the tools in hand.',
  ),
  modelName: unpaddedStringSchema,
  modelVisibility: z.enum(CapabilityModelVisibility),
  modelVisible: z.boolean(),
  description: nonBlankStringSchema,
  version: nonBlankStringSchema,
  privacyClass: nonBlankStringSchema,
  estimatedLatency: z.enum(CapabilityEstimatedLatency),
  timeoutSecond: z.number().int().positive().optional().describe(
    'How many seconds one call may run. The caller sends it as the invoke request timeoutSecond and stops waiting shortly after; a tool that names none runs under the caller\'s own limit.',
  ),
  answeredBy: z.enum(CapabilityAnsweredBy).describe(
    'Which of four things holds the answer: the record, a service on the company machine, a runtime beside the agent, or an external server the company installed, reached through the session server that listed the tool. A caller with no runtime of its own, a public API among them, refuses local rather than forwarding it.',
  ),
  requiresUserPresence: z.boolean(),
  worksOffline: z.boolean(),
  recallSource: z.boolean().optional().describe(
    'The agent asks this tool alongside its own memory whenever it recalls, as the person it recalls for. It takes and answers the recall contract, and only reads.',
  ),
  inputSchema: strictObjectJsonSchema,
  inputIntentSchema: strictObjectJsonSchema.optional(),
  outputSchema: strictObjectJsonSchema,
  inputSchemaStrict: z.literal(true),
  outputSchemaStrict: z.literal(true),
  resultContract: toolResultContractSchema.optional(),
  policyResource: nonBlankStringSchema,
  sideEffectClass: z.enum(CapabilitySideEffect),
  sideEffect: z.enum(CapabilitySideEffect),
  requiresApproval: z.boolean().optional(),
  approvalQuotedField: unpaddedStringSchema.optional().describe(
    'The one input the action delivers exactly as written, such as a message body or a command. The runtime quotes it beneath the approval question; every other input, the recipient included, is stated in the question in plain words.',
  ),
  isBroughtByEveryHarness: z.boolean().optional().describe(
    'Every agent harness brings its own version of this job, such as reading a file. A harness with tools of its own is not offered this one as well.',
  ),
  completionEvidence: completionEvidenceDescriptorSchema.optional(),
  availability: capabilityAvailabilitySchema,
  idempotency: capabilityIdempotencySchema,
}).refine(descriptor => descriptor.modelVisible === (descriptor.modelVisibility === CapabilityModelVisibility.Visible), {
  message: 'modelVisible must match modelVisibility',
}).refine(descriptor => descriptor.sideEffectClass === descriptor.sideEffect, {
  message: 'sideEffectClass must match sideEffect',
}).superRefine((descriptor, context) => {
  if (descriptorRequiresInputIntentSchema(descriptor) && descriptor.inputIntentSchema === undefined) {
    context.addIssue({ code: 'custom', path: ['inputIntentSchema'], message: 'model-visible state-changing capabilities require inputIntentSchema' });
  }
  if (descriptor.recallSource === true && !descriptorKeepsTheRecallContract(descriptor)) {
    context.addIssue({ code: 'custom', path: ['recallSource'], message: 'a recall source only reads, and takes and answers exactly the recall contract' });
  }
  if (descriptor.inputIntentSchema !== undefined && !schemaAcceptsEmptyObject(descriptor.inputIntentSchema)) {
    context.addIssue({ code: 'custom', path: ['inputIntentSchema'], message: 'inputIntentSchema must accept an empty object' });
  }
  if (descriptor.inputIntentSchema !== undefined && !schemaPropertiesAreSubset(descriptor.inputSchema, descriptor.inputIntentSchema)) {
    context.addIssue({ code: 'custom', path: ['inputIntentSchema'], message: 'inputIntentSchema properties must exist in inputSchema' });
  }
});

export const capabilityRegistryResponseSchema = protocolIdentitySchema.extend({
  localOnly: z.boolean(),
  routingCandidates: z.array(z.string()).nullable(),
  deviceCapabilities: z.array(capabilityDescriptorSchema).optional(),
  capabilities: z.array(capabilityDescriptorSchema).optional(),
});

export const toolInvokeContextSchema = z.looseObject({
  requesterPersonID: z.string().optional(),
  requesterEmail: z.string().optional(),
  requesterName: z.string().optional(),
  requesterPlatformUserID: z.string().optional(),
  taskSource: z.string().optional(),
  isScheduledRun: z.boolean().optional(),
  holdID: z.string().optional(),
  taskRunID: z.string().optional(),
  scheduledApprovedCall: z
    .looseObject({
      toolName: z.string(),
      toolInput: z.unknown().optional(),
      approverPersonID: z.string().optional(),
      approvedAt: z.string().optional(),
    })
    .optional(),
  conversationID: z.string().optional(),
  conversationType: z.string().optional(),
  channelID: z.string().optional(),
  channelName: z.string().optional(),
  replyTargetID: z.string().optional(),
  platform: z.string().optional(),
});

export const actorContextSchema = z.looseObject({
  personID: z.string().optional(),
  email: z.string().optional(),
  displayName: z.string().optional(),
  source: z.string().optional(),
  scopes: z.array(z.string()).optional(),
  isAdmin: z.boolean().optional(),
});

export const workspaceFileSchema = z.strictObject({
  workspacePath: unpaddedStringSchema,
  filename: z.string().optional(),
  contentBase64: nonBlankStringSchema,
  sha256: z.string().regex(/^[a-f0-9]{64}$/).optional(),
});

export const openedFileSchema = z.strictObject({
  path: nonBlankStringSchema,
  filename: nonBlankStringSchema,
  contentType: nonBlankStringSchema,
  sizeBytes: z.number().int().nonnegative(),
  address: nonBlankStringSchema,
});

export const toolInvokeTransportSchema = z.strictObject({
  workspaceFile: workspaceFileSchema.optional(),
  openedFiles: z.array(openedFileSchema).optional(),
});

export const toolInvokeRequestSchema = z.looseObject({
  toolName: z.string(),
  input: jsonValueSchema,
  idempotencyKey: z.string().optional(),
  context: toolInvokeContextSchema.optional(),
  actor: actorContextSchema.optional(),
  transport: toolInvokeTransportSchema.optional(),
  executionMode: z.enum(ExecutionMode).optional(),
  requiresUserPresence: z.boolean().optional(),
  privacyClass: z.string().optional(),
  sessionID: z.string().optional(),
  parentJobID: z.string().optional(),
  grantID: z.string().optional(),
  resourceScope: resourceScopeSchema.optional(),
  timeoutSecond: nonNegativeIntegerSchema.optional(),
});

export const toolInvokeResponseSchema = z.strictObject({
  provider: z.string(),
  selectedBackend: z.string(),
  toolName: z.string(),
  outcome: z.enum(ToolOutcome).optional(),
  effects: z.array(resourceEffectSchema).optional(),
  status: z.string().optional(),
  content: z.string().optional(),
  isError: z.boolean().optional(),
  message: z.string().optional(),
  errorCode: z.string().optional(),
  failureStage: z.string().optional(),
  retryable: z.boolean().optional(),
  safeRetry: z.boolean().optional(),
  result: jsonValueSchema,
});

export const approvalTargetSchema = z.strictObject({
  inputField: z.string().optional(),
  id: z.string().optional(),
  ids: z.array(z.string()).optional(),
  title: z.string().optional(),
  address: z.string().optional().describe(
    'An address that tells the target apart from another directory member rendered to the same name, printed on a line of its own beneath the approval question.',
  ),
  startsAt: z.string().optional(),
  preview: z.string().optional(),
  facts: z.record(z.string(), jsonValueSchema).optional().describe(
    'What the person deciding needs to know about the action, as structured data. The approval question states it in plain words; it is never printed as given.',
  ),
  detail: z.string().optional().describe(
    'The exact record of what the action does, printed folded beneath the approval question where the person deciding can open it. The model wording the question is not shown it.',
  ),
  handoffID: z.string().optional(),
});

export type ApprovalTarget = z.infer<typeof approvalTargetSchema>;
export type CapabilityDescriptor = z.infer<typeof capabilityDescriptorSchema>;
export type WorkspaceFile = z.infer<typeof workspaceFileSchema>;
export type ToolInvokeTransport = z.infer<typeof toolInvokeTransportSchema>;
export type ToolInvokeRequest = z.infer<typeof toolInvokeRequestSchema>;
export type ToolInvokeResponse = z.infer<typeof toolInvokeResponseSchema>;

export const capabilityDescriptorMetaKey = 'kim.intern/descriptor';
export const capabilityRequesterMetaKey = 'kim.intern/requester';
export const capabilityAnsweredFilesMetaKey = 'kim.intern/answered-files';
