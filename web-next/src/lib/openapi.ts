/* ════════════════════════════════════════════════
   Reads the API's own OpenAPI document into the
   shape the developers page draws. Nothing about an
   operation is written by hand on that page: if the
   server changes, the page changes.
   ════════════════════════════════════════════════ */

type Json = Record<string, unknown>

export interface Schema {
  $ref?: string
  type?: string | Array<string>
  format?: string
  description?: string
  enum?: Array<unknown>
  items?: Schema
  properties?: Record<string, Schema>
  required?: Array<string>
  examples?: Array<unknown>
  default?: unknown
  minimum?: number
  maximum?: number
  maxLength?: number
}

interface SpecOperation {
  operationId?: string
  summary?: string
  description?: string
  tags?: Array<string>
  'x-session-only'?: boolean
  security?: Array<Record<string, Array<string>>>
  parameters?: Array<{
    name: string
    in: string
    required?: boolean
    description?: string
    schema?: Schema
  }>
  requestBody?: { content?: Record<string, { schema?: Schema }> }
  responses?: Record<
    string,
    { description?: string; content?: Record<string, { schema?: Schema }> }
  >
}

export interface OpenApiSpec {
  info?: { title?: string; version?: string; description?: string }
  tags?: Array<{ name: string; description?: string }>
  paths?: Record<string, Record<string, SpecOperation>>
  webhooks?: Record<string, { post?: SpecOperation }>
  components?: { schemas?: Record<string, Schema> }
}

/** One row of a field table. Nested fields are flattened: `host.name`,
 *  `data[].id`. */
export interface Field {
  name: string
  type: string
  required: boolean
  description: string
}

export interface Operation {
  id: string
  /** Only a signed-in person can call it; a token cannot. */
  sessionOnly: boolean
  /** The same operation as an AI connector tool a token can use; null if it
   *  is not one. */
  tool: string | null
  method: string
  path: string
  summary: string
  description: string
  scopes: Array<string>
  params: Array<Field & { in: string }>
  body: Array<Field>
  /** A request body with the required fields filled in, for the example. */
  bodyExample: unknown
  status: string
  /** `json`, or the content type when the answer is a file. */
  returns: string
  response: Array<Field>
}

export interface ApiReference {
  title: string
  version: string
  groups: Array<{
    tag: string
    description: string
    operations: Array<Operation>
  }>
  scopes: Array<{ scope: string; operations: Array<string> }>
  events: Array<{ type: string; description: string }>
  operationCount: number
  toolCount: number
}

const METHODS = ['get', 'post', 'put', 'patch', 'delete']
const MAX_DEPTH = 3

function resolve(spec: OpenApiSpec, s: Schema | undefined): Schema {
  let cur = s ?? {}
  for (let i = 0; i < 10 && cur.$ref; i++) {
    const name = cur.$ref.replace('#/components/schemas/', '')
    cur = spec.components?.schemas?.[name] ?? {}
  }
  return cur
}

function baseType(s: Schema): { type: string; nullable: boolean } {
  const types = Array.isArray(s.type) ? s.type : s.type ? [s.type] : []
  return {
    type: types.find((t) => t !== 'null') ?? 'any',
    nullable: types.includes('null'),
  }
}

/** A short human name for a schema's type: `integer`, `string[]`,
 *  `"active" | "paused"`, `date-time`, `object | null`. */
export function typeName(
  spec: OpenApiSpec,
  schema: Schema | undefined,
): string {
  const s = resolve(spec, schema)
  const { type, nullable } = baseType(s)
  let name = type
  if (s.enum?.length) name = s.enum.map((v) => JSON.stringify(v)).join(' | ')
  else if (type === 'array') name = `${typeName(spec, s.items)}[]`
  else if (type === 'string' && s.format) name = s.format
  return nullable ? `${name} | null` : name
}

/** Flattens an object schema into table rows. */
export function schemaFields(
  spec: OpenApiSpec,
  schema: Schema | undefined,
  prefix = '',
  depth = 0,
): Array<Field> {
  const s = resolve(spec, schema)
  const rows: Array<Field> = []
  for (const [key, raw] of Object.entries(s.properties ?? {})) {
    if (key === '$schema') continue
    const prop = resolve(spec, raw)
    const name = prefix + key
    rows.push({
      name,
      type: typeName(spec, prop),
      required: s.required?.includes(key) ?? false,
      // A description on the reference itself wins over the shared type's.
      description: raw.description ?? prop.description ?? '',
    })
    if (depth >= MAX_DEPTH) continue
    const { type } = baseType(prop)
    if (type === 'object') {
      rows.push(...schemaFields(spec, prop, `${name}.`, depth + 1))
    } else if (type === 'array') {
      const item = resolve(spec, prop.items)
      if (baseType(item).type === 'object') {
        rows.push(...schemaFields(spec, item, `${name}[].`, depth + 1))
      }
    }
  }
  return rows
}

function exampleValue(spec: OpenApiSpec, schema: Schema | undefined): unknown {
  const s = resolve(spec, schema)
  if (s.examples?.length) return s.examples[0]
  if (s.default !== undefined) return s.default
  if (s.enum?.length) return s.enum[0]
  switch (baseType(s).type) {
    case 'integer':
    case 'number':
      return s.minimum ?? 1
    case 'boolean':
      return true
    case 'array':
      return [exampleValue(spec, s.items)]
    case 'object': {
      const out: Json = {}
      for (const key of s.required ?? []) {
        out[key] = exampleValue(spec, s.properties?.[key])
      }
      return out
    }
    default:
      return 'string'
  }
}

function jsonSchema(
  content: Record<string, { schema?: Schema }> | undefined,
): Schema | undefined {
  return content?.['application/json']?.schema
}

/** Turns the document into what the page draws. Groups follow the document's
 *  tag list; operations within a group are sorted by path, then method. */
export function readSpec(spec: OpenApiSpec): ApiReference {
  const groups = new Map<string, Array<Operation>>()
  const scopes = new Map<string, Array<string>>()
  let toolCount = 0

  const paths = Object.keys(spec.paths ?? {}).sort()
  for (const path of paths) {
    for (const method of METHODS) {
      const op = spec.paths?.[path]?.[method]
      if (!op?.operationId) continue

      const ok = Object.entries(op.responses ?? {}).find(([status]) =>
        status.startsWith('2'),
      )
      const okTypes = Object.keys(ok?.[1].content ?? {})
      const file = okTypes.find((t) => !t.includes('json'))
      const body = jsonSchema(op.requestBody?.content)
      const opScopes =
        op.security?.flatMap((s) => Object.values(s).flat()) ?? []
      const sessionOnly = op['x-session-only'] === true
      const tool =
        file || sessionOnly ? null : op.operationId.replaceAll('-', '_')
      if (tool) toolCount++

      const entry: Operation = {
        id: op.operationId,
        sessionOnly,
        tool,
        method: method.toUpperCase(),
        path,
        summary: op.summary ?? op.operationId,
        description: op.description ?? '',
        scopes: opScopes,
        params: (op.parameters ?? [])
          .filter((p) => p.in === 'path' || p.in === 'query')
          .map((p) => ({
            name: p.name,
            in: p.in,
            type: typeName(spec, p.schema),
            required: p.required ?? false,
            description: p.description ?? p.schema?.description ?? '',
          })),
        body: body ? schemaFields(spec, body) : [],
        bodyExample: body ? exampleValue(spec, body) : undefined,
        status: ok?.[0] ?? '200',
        returns: file ?? 'json',
        response: file ? [] : schemaFields(spec, jsonSchema(ok?.[1].content)),
      }
      const tag = op.tags?.[0] ?? 'Other'
      groups.set(tag, [...(groups.get(tag) ?? []), entry])
      for (const scope of opScopes) {
        scopes.set(scope, [...(scopes.get(scope) ?? []), entry.id])
      }
    }
  }

  const all = [...groups.values()].flat()
  const tagList = spec.tags ?? []
  const rank = (tag: string) => {
    const i = tagList.findIndex((t) => t.name === tag)
    return i < 0 ? tagList.length : i
  }
  return {
    title: spec.info?.title ?? 'API',
    version: spec.info?.version ?? '',
    // In the order the document lists its tags; a tag it does not list goes last.
    groups: [...groups.entries()]
      .map(([tag, operations]) => ({
        tag,
        description: tagList.find((t) => t.name === tag)?.description ?? '',
        operations,
      }))
      .sort((x, y) => rank(x.tag) - rank(y.tag)),
    scopes: [...scopes.entries()]
      .map(([scope, operations]) => ({ scope, operations }))
      // read:x before write:x, grouped by what they cover.
      .sort((a, b) => {
        const [av, an = ''] = a.scope.split(':')
        const [bv, bn = ''] = b.scope.split(':')
        return an.localeCompare(bn) || av.localeCompare(bv)
      }),
    events: Object.entries(spec.webhooks ?? {})
      .map(([type, item]) => ({
        type,
        description: item.post?.summary ?? '',
      }))
      .sort((a, b) => a.type.localeCompare(b.type)),
    operationCount: all.length,
    toolCount,
  }
}

/** A curl command for the operation, with placeholders left readable. */
export function curlFor(op: Operation, origin: string): string {
  const lines = [
    `curl ${op.method === 'GET' ? '' : `-X ${op.method} `}"${origin}/api/v1${op.path}"`,
  ]
  lines.push(`  -H "Authorization: Bearer $NATIONCAM_TOKEN"`)
  if (op.bodyExample !== undefined) {
    lines.push(`  -H "Content-Type: application/json"`)
    lines.push(`  -d '${JSON.stringify(op.bodyExample)}'`)
  }
  if (op.returns !== 'json') lines.push(`  -o out.${op.returns.split('/')[1]}`)
  return lines.join(' \\\n')
}
