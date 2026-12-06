// Installation tabs and launch commands transplanted from getConnectHubAgents /
// claudeCodeVariant in kiss-kedaya/sub2api, commit
// 7c17e8a01fcdd2cb2afcc2137269a91f6e57133d. Secret/model config stays in UseKeyModal.
import type { ConnectClient } from './connectHub'
export const CONNECT_GUIDES: Partial<Record<ConnectClient, {
  officialDocsUrl: string
  installTabs: { id: string; label: string; command: string }[]
  launchCommand: string
}>> = {
  claude: {
    officialDocsUrl: 'https://docs.anthropic.com/en/docs/claude-code',
    installTabs: [
      { id: 'homebrew', label: 'Homebrew', command: 'brew install --cask claude-code' },
      { id: 'scoop', label: 'Scoop', command: 'scoop install claude-code' },
      { id: 'winget', label: 'WinGet', command: 'winget install Anthropic.ClaudeCode' },
      { id: 'unix', label: 'macOS / Linux', command: 'curl -fsSL https://claude.ai/install.sh | bash' },
      { id: 'windows', label: 'Windows', command: 'irm https://claude.ai/install.ps1 | iex' },
    ],
    launchCommand: 'claude'
  },
  codex: {
    officialDocsUrl: 'https://developers.openai.com/codex/',
    installTabs: [
        { id: 'npm', label: 'npm', command: 'npm install -g @openai/codex' },
        { id: 'homebrew', label: 'Homebrew', command: 'brew install --cask codex' },
      ],
    launchCommand: 'codex'
  },
  gemini: {
    officialDocsUrl: 'https://github.com/google-gemini/gemini-cli',
    installTabs: [
        { id: 'npm', label: 'npm', command: 'npm install -g @google/gemini-cli' },
        { id: 'homebrew', label: 'Homebrew', command: 'brew install gemini-cli' },
      ],
    launchCommand: 'gemini'
  }
}
