import type { CustomApi } from '@/api/admin/customUpstream'

export interface ApiExample {
  api: Partial<CustomApi>
  samples: { request: unknown; submitted: unknown; queried?: unknown }
}

/** Starting points with answers to look at. Everything in them can be changed. */
export const apiExamples = {
  seedance: {
    api: {
      id: 'seedance', name: 'Seedance', auth: { in: 'bearer' },
      submit: { method: 'POST', path: '/api/v3/contents/generations/tasks' }, model_param: 'model', async: true,
      query: { method: 'GET', path: '/api/v3/contents/generations/tasks/{task_id}' },
      others: [{ method: 'DELETE', path: '/api/v3/contents/generations/tasks/{task_id}' }],
      response: {
        task_id: 'id', status: 'status', succeeded: ['succeeded'], failed: ['failed', 'cancelled', 'expired'],
        result: 'content.video_url', error: 'error.message'
      },
      usage: { kind: 'tokens', output_path: 'usage.completion_tokens' }
    },
    samples: {
      request: { model: 'doubao-seedance-2-5-260628', content: [{ type: 'text', text: 'A cat walks along the beach' }], resolution: '720p', duration: 5 },
      submitted: { id: 'cgt-20261227-example' },
      queried: {
        id: 'cgt-20261227-example', model: 'doubao-seedance-2-5-260628', status: 'succeeded',
        content: { video_url: 'https://example.com/video.mp4' }, usage: { completion_tokens: 108900, total_tokens: 108900 },
        resolution: '720p', ratio: '16:9', duration: 5
      }
    }
  },
  task: {
    api: {
      auth: { in: 'bearer' }, submit: { method: 'POST', path: '/v1/videos' }, model_param: 'model', async: true,
      query: { method: 'GET', path: '/v1/videos/{task_id}' },
      response: {
        task_id: 'data.task_id', status: 'data.status', succeeded: ['success'], failed: ['failed'], result: 'data.video_url', error: 'data.error'
      },
      usage: { kind: 'units', unit: 'second', response_path: 'data.duration', request_path: 'duration' }
    },
    samples: {
      request: { model: 'my-video-model', prompt: 'A cat walks along the beach', duration: 5 },
      submitted: { code: 0, data: { task_id: 'task-123' } },
      queried: { code: 0, data: { task_id: 'task-123', status: 'success', video_url: 'https://example.com/video.mp4', duration: 5, error: '' } }
    }
  },
  direct: {
    api: {
      auth: { in: 'header', name: 'x-api-key' }, submit: { method: 'POST', path: '/v1/images/generate' }, model_param: 'model', async: false,
      response: { result: 'images.0.url', error: 'error.message' },
      usage: { kind: 'units', unit: 'image', response_path: 'images.#', request_path: 'count', default: 1 }
    },
    samples: {
      request: { model: 'my-image-model', prompt: 'A cat on the beach', count: 2 },
      submitted: { images: [{ url: 'https://example.com/1.png' }, { url: 'https://example.com/2.png' }] }
    }
  }
} satisfies Record<string, ApiExample>
export type ApiExampleName = keyof typeof apiExamples
