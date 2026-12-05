import { describe, expect, it } from 'vitest'
import type { OpenApiSpec } from '@/lib/openapi'
import { curlFor, readSpec } from '@/lib/openapi'

const spec: OpenApiSpec = {
  info: { title: 'NationCam API', version: '1.0.0' },
  tags: [{ name: 'Archive', description: 'Stills.' }, { name: 'Cameras' }],
  paths: {
    '/cameras/{camera_id}': {
      get: {
        operationId: 'get-camera',
        summary: 'Get a camera',
        tags: ['Cameras'],
        security: [{ credential: ['read:cameras'] }],
        parameters: [
          {
            name: 'camera_id',
            in: 'path',
            required: true,
            schema: { type: 'integer', description: 'The camera' },
          },
          { name: 'X-Other', in: 'header', schema: { type: 'string' } },
        ],
        responses: {
          '200': {
            content: {
              'application/json': {
                schema: { $ref: '#/components/schemas/Camera' },
              },
            },
          },
          default: { content: { 'application/json': { schema: {} } } },
        },
      },
      patch: {
        operationId: 'update-camera',
        summary: 'Edit a camera',
        tags: ['Cameras'],
        security: [{ credential: ['write:cameras'] }],
        requestBody: {
          content: {
            'application/json': {
              schema: {
                type: 'object',
                required: ['name'],
                properties: {
                  name: { type: 'string', examples: ['Dock'] },
                  note: { type: ['string', 'null'] },
                },
              },
            },
          },
        },
        responses: {
          '200': { content: { 'application/json': { schema: {} } } },
        },
      },
    },
    '/invites/accept': {
      post: {
        operationId: 'accept-invite',
        tags: ['Cameras'],
        'x-session-only': true,
        security: [{ credential: [] }],
        responses: {
          '200': { content: { 'application/json': { schema: {} } } },
        },
      },
    },
    '/cameras/{camera_id}/still.jpg': {
      get: {
        operationId: 'get-camera-still',
        tags: ['Archive'],
        security: [{ credential: ['read:archive'] }],
        responses: { '200': { content: { 'image/jpeg': {} } } },
      },
    },
  },
  webhooks: {
    'camera.paused': { post: { summary: 'A camera was paused.' } },
    'camera.created': { post: { summary: 'A camera was added.' } },
  },
  components: {
    schemas: {
      Camera: {
        type: 'object',
        required: ['id', 'status'],
        properties: {
          id: { type: 'integer' },
          status: { type: 'string', enum: ['active', 'paused'] },
          created_at: { type: 'string', format: 'date-time' },
          location: {
            $ref: '#/components/schemas/Place',
            description: 'Where it is',
          },
          tags: { type: 'array', items: { type: 'string' } },
          frames: {
            type: 'array',
            items: { $ref: '#/components/schemas/Place' },
          },
        },
      },
      Place: {
        type: ['object', 'null'],
        description: 'A place',
        properties: { name: { type: 'string' } },
      },
    },
  },
}

describe('readSpec', () => {
  const ref = readSpec(spec)

  it('groups operations by tag and counts tools', () => {
    expect(ref.groups.map((g) => g.tag)).toEqual(['Archive', 'Cameras'])
    expect(ref.groups[0].description).toBe('Stills.')
    expect(ref.operationCount).toBe(4)
    // The still is a file and the invite is sign-in only: neither is a tool.
    expect(ref.toolCount).toBe(2)
    const invite = ref.groups[1].operations[2]
    expect(invite).toMatchObject({ sessionOnly: true, tool: null })
  })

  it('flattens response fields and resolves references', () => {
    const get = ref.groups[1].operations[0]
    expect(get.params).toEqual([
      {
        name: 'camera_id',
        in: 'path',
        type: 'integer',
        required: true,
        description: 'The camera',
      },
    ])
    const byName = Object.fromEntries(get.response.map((f) => [f.name, f]))
    expect(byName.id).toMatchObject({ type: 'integer', required: true })
    expect(byName.status.type).toBe('"active" | "paused"')
    expect(byName.created_at.type).toBe('date-time')
    expect(byName.location).toMatchObject({
      type: 'object | null',
      description: 'Where it is',
    })
    expect(byName['location.name'].type).toBe('string')
    expect(byName.tags.type).toBe('string[]')
    expect(byName['frames[].name']).toBeDefined()
  })

  it('lists scopes, read before write, and events by name', () => {
    expect(ref.scopes.map((s) => s.scope)).toEqual([
      'read:archive',
      'read:cameras',
      'write:cameras',
    ])
    expect(ref.events.map((e) => e.type)).toEqual([
      'camera.created',
      'camera.paused',
    ])
  })

  it('writes a curl example with the required body', () => {
    const patch = ref.groups[1].operations[1]
    expect(patch.tool).toBe('update_camera')
    const curl = curlFor(patch, 'https://nationcam.com')
    expect(curl).toContain(
      '-X PATCH "https://nationcam.com/api/v1/cameras/{camera_id}"',
    )
    expect(curl).toContain(`-d '{"name":"Dock"}'`)
    const still = ref.groups[0].operations[0]
    expect(still.tool).toBeNull()
    expect(curlFor(still, 'https://nationcam.com')).toContain('-o out.jpeg')
  })
})
