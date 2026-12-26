// Complete catalogue for tooling and explicitly requested full loads.
import consoleMessages from './console'
import admin from './admin'
import supplier from './supplier'
export default {
 ...consoleMessages, admin, ...supplier }
