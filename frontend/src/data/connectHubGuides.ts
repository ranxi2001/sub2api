import type { ConnectClient } from './connectHub'

export interface ConnectGuideInstallTab {
  id: string
  label: string
  command: string
}

export interface ConnectGuide {
  officialDocsUrl: string
  cliDocsUrl?: string
  secondaryDocsUrl?: string
  installTabs: ConnectGuideInstallTab[]
  launchCommand: string
  secondaryLaunchCommand?: string
}

export const CONNECT_GUIDES: Record<ConnectClient, ConnectGuide> = {
  codex: {
    officialDocsUrl: 'https://developers.openai.com/codex/',
    installTabs: [
      { id: 'npm', label: 'npm', command: 'npm install -g @openai/codex' },
      { id: 'homebrew', label: 'Homebrew', command: 'brew install --cask codex' }
    ],
    launchCommand: 'codex'
  },
  claude: {
    officialDocsUrl: 'https://code.claude.com/docs/en/desktop',
    cliDocsUrl: 'https://code.claude.com/docs/en/setup',
    installTabs: [
      { id: 'homebrew', label: 'Homebrew', command: 'brew install --cask claude-code' },
      { id: 'scoop', label: 'Scoop', command: 'scoop install claude-code' },
      { id: 'winget', label: 'WinGet', command: 'winget install Anthropic.ClaudeCode' },
      { id: 'unix', label: 'macOS / Linux', command: 'curl -fsSL https://claude.ai/install.sh | bash' },
      { id: 'windows', label: 'Windows', command: 'irm https://claude.ai/install.ps1 | iex' }
    ],
    launchCommand: 'claude'
  },
  antigravity: {
    officialDocsUrl: 'https://antigravity.google/docs/getting-started',
    secondaryDocsUrl: 'https://github.com/google-gemini/gemini-cli',
    installTabs: [
      {
        id: 'agy-ps',
        label: 'Antigravity CLI · Windows PowerShell',
        command: 'irm https://antigravity.google/cli/install.ps1 | iex'
      },
      {
        id: 'agy-cmd',
        label: 'Antigravity CLI · Windows CMD',
        command: 'curl -fsSL https://antigravity.google/cli/install.cmd -o install.cmd && install.cmd && del install.cmd'
      },
      {
        id: 'agy-unix',
        label: 'Antigravity CLI · macOS / Linux',
        command: 'curl -fsSL https://antigravity.google/cli/install.sh | bash'
      },
      { id: 'gemini-npm', label: 'Gemini CLI · npm', command: 'npm install -g @google/gemini-cli' },
      { id: 'gemini-brew', label: 'Gemini CLI · Homebrew', command: 'brew install gemini-cli' }
    ],
    launchCommand: 'agy',
    secondaryLaunchCommand: 'gemini'
  }
}
