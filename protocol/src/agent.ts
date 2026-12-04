import { z } from 'zod';

import { nonNegativeIntegerSchema } from './common.ts';

export const agentPartSourceSchema = z.looseObject({
  platform: z.string().optional(),
  messageID: z.string().optional(),
  fileID: z.string().optional(),
  observationID: z.string().optional(),
  toolName: z.string().optional(),
});

export const agentImagePartSchema = z.looseObject({
  mimeType: z.string().optional(),
  dataBase64: z.string().optional(),
  path: z.string().optional(),
  filename: z.string().optional(),
  width: nonNegativeIntegerSchema.optional(),
  height: nonNegativeIntegerSchema.optional(),
});

export const agentFilePartSchema = z.looseObject({
  path: z.string().optional(),
  filename: z.string().optional(),
  contentType: z.string().optional(),
  sizeBytes: nonNegativeIntegerSchema.optional(),
  markdownPreview: z.string().optional(),
  conversionStatus: z.string().optional(),
  conversionMessage: z.string().optional(),
});

const agentPartMetadataSchema = z.looseObject({
  source: agentPartSourceSchema.optional(),
  visibility: z.string().optional(),
});

export const agentPartSchema = z.discriminatedUnion('type', [
  agentPartMetadataSchema.extend({
    type: z.literal('text'),
    text: z.string(),
  }),
  agentPartMetadataSchema.extend({
    type: z.literal('image'),
    image: agentImagePartSchema,
    file: agentFilePartSchema.optional(),
  }),
  agentPartMetadataSchema.extend({
    type: z.literal('file'),
    file: agentFilePartSchema,
  }),
]);

export const agentMessageSchema = z.looseObject({
  role: z.string(),
  parts: z.array(agentPartSchema).optional(),
});

export type AgentMessage = z.infer<typeof agentMessageSchema>;
