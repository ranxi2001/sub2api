export default {
  title: 'Price matrix',
  intro: 'Enter each price in {currency}. Token rates are per million tokens; other rates use the field unit.',
  draftHint: 'The matrix starts as a separate blank draft and does not import the current formula. Your current formula is kept until you confirm a replacement.',
  fields: 'Use unique field names and provide distinct, non-empty enum values before using the matrix.',
  limit: 'The conditions exceed 64 combinations. Reduce the number of values or edit the formula directly.',
  rowCount: '{count} condition combinations', allRequests: 'All requests',
  base: 'Base charge ({currency})', baseRow: 'Row {row} base charge ({currency})',
  rate: '{currency} per {unit}', rateRow: 'Row {row}, {field}, {currency} per {unit}',
  units: { second: 'second', count: 'count', credit: 'credit', token: 'token' }, millionTokens: '1 million tokens',
  preview: 'Preview formula', price: 'Enter a non-negative price in every box (use 0 when there is no charge).',
  confirmHint: 'Confirm to replace the current formula with this preview. You can undo the replacement while this editor remains open.',
  apply: 'Replace formula', cancel: 'Cancel', undo: 'Undo matrix replacement',
}
