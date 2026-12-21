export default {
  title: 'Channel funds ledger', unit: 'All amounts: CNY',
  from: 'Start time (inclusive)', until: 'End time (exclusive)', calculate: 'Calculate profit',
  today: 'Today', last7: 'Last 7 days', thisMonth: 'This month',
  timezone: 'Select and view times in {timezone}.', updated: 'Queried: {time}',
  income: 'Total recharges', cost: 'Total costs', profit: 'Profit', margin: 'Profit margin', knownOnly: 'Recorded amounts',
  formula: 'Profit = total recharges − total costs. Margin = profit ÷ total recharges × 100%. All values use the site CNY accounting convention, with no FX conversion. A zero recharge total has no defined margin.',
  unknownIncome: '{count} recharge records have no stored amount and are excluded. Profit covers only recorded amounts.',
  bookValue: '{count} recharge records use the credited amount under the CNY accounting convention.',
  refundNote: '{count} orders have refunds. This report uses original recharge amounts without subtracting refunds; review refund details in User recharge records.',
  legacyCards: '{count} historical card orders have no redemption link. Their retained credit records are included once without adding duplicate orders.',
  incomeDetails: 'Recharge income details', costDetails: 'Channel cost details', amount: 'Amount (CNY)',
  notCounted: 'Amount unknown; excluded', empty: 'No records in this period.', page: 'Page {page} · {total} records',
  invalid: 'Select valid dates with an end time after the start.',
  failed: 'Query failed. The previous result and its period are retained. Retry or narrow the period.', loading: 'Calculating the selected period…'
}
