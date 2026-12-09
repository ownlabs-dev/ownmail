import { activityModule } from './activity/index.ts'
import { adminsModule } from './admins/index.ts'
import { backupsModule } from './backups/index.ts'
import { mailModule, organisationsModule } from './mail/index.ts'
import { queueModule } from './queue/index.ts'
import { settingsModule } from './settings/index.ts'
import { statusModule } from './status/index.ts'
import { tokensModule } from './tokens/index.ts'
import type { PanelModule } from './types.ts'

// The order is the order of the entries in the sidebar, within each group.
export const modules: PanelModule[] = [mailModule, organisationsModule, queueModule, statusModule, activityModule, settingsModule, backupsModule, adminsModule, tokensModule]
