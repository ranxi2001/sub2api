/// <reference types="vite/client" />

interface ImportMetaEnv {
  readonly VITE_API_BASE_URL: string
  readonly BASE_URL: string
}

interface ImportMeta {
  readonly env: ImportMetaEnv
}

declare module '*.vue' {
  import type { DefineComponent } from 'vue'
  const component: DefineComponent<{}, {}, any>
  export default component
}

declare module '*.md?raw' {
  const content: string
  export default content
}

declare module 'virtual:settings-fields' {
  type Copy = string | [string, string]
  export interface SettingsField {
    id: string
    tab: string
    section?: string
    label: Copy
    hint?: Copy
  }
  const fields: SettingsField[]
  export default fields
}
