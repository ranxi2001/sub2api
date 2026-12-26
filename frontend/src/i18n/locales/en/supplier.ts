export default {
  supplierPortal: {
    ops: 'Supplier operations', board: 'Group board', settings: 'Supplier settings', suppliers: 'Suppliers', supplier: 'Supplier',
    invited: 'You’re signing up with a supplier invitation. Supplier access will be enabled automatically.',
    identity: 'Supplier access', identityHint: 'Turning this off pauses this user’s supplier accounts.',
    inviteLink: 'Supplier registration link', resetInvite: 'Reset invitation link', resetWarning: 'The old link will stop working immediately. Reset it?',
    supplierCount: 'Suppliers', pendingCount: 'Pending accounts', supplyingCount: 'Supplying accounts', disabledCount: 'Disabled suppliers',
    supplierName: 'Name', contactInfo: 'Contact details', source: 'Source', sources: { invite: 'Invitation', grant: 'Granted', admin: 'Admin created' },
    accountCount: 'Accounts', countHint: 'Distinct accounts on the board and in the review queue', defaultRate: 'Default settlement rate', active: 'Enabled', disabled: 'Disabled',
    edit: 'Edit supplier', loginPending: 'Supplier created. Login not created yet. Check the details and retry.', actionError: 'Action failed. Please try again.',
    supplying: 'Supplying', paused: 'Paused', unscheduled: 'Scheduling off', effectiveRate: 'Effective rate', groupName: 'Group', unbound: 'Unassigned', reason: 'Reason',
    reasons: {
      pending_rate: 'Rate pending', no_rule_matched: 'No matching rule', policy: 'Blocked by supply policy',
      supplier_binding_forbidden: 'Blocked by supply policy', group_unavailable: 'Group unavailable'
    },
    rules: 'Automatic group rules', addRule: 'Add rule', pattern: 'Model prefix', patternHint: 'Prefix match; leave blank for all models', targets: 'Target groups',
    overrides: 'Supplier overrides', choose: 'Choose a supplier', clearOverride: 'Clear override', reevaluated: 'Unassigned accounts have been re-evaluated.',
    ruleRequired: 'Enter a platform and select target groups for each rule.', addKey: 'Add key', batchHint: 'Paste one key per line, up to 100. Batch account names are numbered automatically.',
    deleteAccount: 'Delete account', deleteConfirm: 'Delete “{name}”? This cannot be undone.',
    batchLimit: 'This paste exceeds the 100-key limit. Paste a smaller batch.',
    title: 'Supplier portal', overview: 'Overview', accounts: 'Accounts', usage: 'Usage', billing: 'Billing',
    refresh: 'Refresh', empty: 'No supplier accounts yet', name: 'Account name', platform: 'Platform',
    type: 'Type', key: 'API key', base: 'Base URL', declaredRate: 'Declared rate', settlementRate: 'Settlement rate',
    import: 'Submit account', pending: 'Pending review', approved: 'Approved', rejected: 'Rejected',
    allowDistillation: 'Allow distillation tasks', forbidDistillation: 'Forbid distillation use',
    forbidCoding: 'Forbid coding annotation use', allowHint: 'Off by default. Opt in to accept distillation tasks.',
    forbidDistillationHint: 'Do not use this account for distillation.', forbidCodingHint: 'Do not use this account for coding annotation.',
    save: 'Save policies', start: 'Start', stop: 'Stop', requests: 'Requests', accrued: 'Accrued amount',
    concurrency: 'Concurrency', rpm: 'RPM', tpm: 'TPM', date: 'Date', from: 'From', to: 'To', apply: 'Apply dates', rateHistory: 'Rate changes', oldRate: 'Previous rate', model: 'Model', error: 'Could not load supplier data',
    adminTitle: 'Suppliers', review: 'Review queue', create: 'Create supplier', contact: 'Contact', note: 'Settlement note',
    email: 'Login email', password: 'Temporary password', createLogin: 'Create login', approve: 'Set rate and approve', reject: 'Reject', rate: 'Settlement rate', disable: 'Disable', enable: 'Enable', groups: 'Supply policy', distillationGroup: 'Distillation group', codingGroup: 'Coding annotation group'
  }
}
