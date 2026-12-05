export default {
  install: 'Install your client', officialDocs: 'Official installation guide', launch: 'After configuring, open a new terminal in your project and run:',
  title: 'Connection hub', description: 'Choose a client and an existing Key to view its configuration or import it into CC Switch on this device.',
  chooseClient: '1 · Choose a client', chooseKey: '2 · Choose an API Key', configure: '3 · Configure your client',
  clients: { claude: 'Claude Code', codex: 'Codex', gemini: 'Gemini CLI', ccswitch: 'CC Switch' },
  clientHints: { claude: 'Terminal coding assistant', codex: 'Terminal and editor', gemini: 'Terminal coding assistant', ccswitch: 'Local configuration manager' },
  createKey: 'Create Key', search: 'Search Key names', searchButton: 'Search', loading: 'Loading Keys and connection settings…',
  loadError: 'Unable to load connection details. Please retry.', retry: 'Retry', empty: 'No Keys found. Create one or adjust your search.',
  keyLabel: 'API Key', selectKey: 'Select an available Key', noGroup: 'No group', unavailable: 'Unavailable for this client',
  previous: 'Previous', next: 'Next', page: 'Page {page} / {pages}',
  compatibility: 'Disabled, expired, exhausted, ungrouped or incompatible Keys cannot be configured. Clients follow the primary group protocol; model availability still depends on the Key’s actual authorization.',
  manageKeys: 'Manage Keys, groups and limits', group: 'Primary group / protocol',
  multiGroup: 'This Key has multiple groups. Examples use the primary group protocol; the server decides routing and model permissions.',
  importClient: 'Client to import', importConsent: 'Import sends this Key and endpoint to CC Switch on this device. Only do this on a trusted device.',
  import: 'Import into CC Switch', importHelp: 'The browser cannot confirm that the app opened. If nothing happens, check that CC Switch is installed, allow the app to open, or use manual configuration below.',
  manual: 'View manual configuration', selectHint: 'Select a compatible, available Key first. If none match, check your groups in Key management or create a Key.',
  secretHint: 'Configuration contains your secret. Do not share screenshots of it. This hub sends no model test requests.'
}
