import subsiteAdmin from './subsiteAdmin'
import companySites from './companySites'
import teams from './teams'
// Complete catalogue for tooling and explicitly requested full loads.
import consoleMessages from './console'
import admin from './admin'
export default {
 subsiteAdmin,companySites,
 teams, ...consoleMessages, admin }
