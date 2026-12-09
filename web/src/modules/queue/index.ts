import './queue.css'
import { SendIcon } from '../../shared/ui/index.ts'
import { AREA } from '../../shared/areas/index.ts'
import { useQuery } from '../../shared/query/index.ts'
import type { PanelModule } from '../types.ts'
import { listQueue, queueKey } from './api.ts'

// The number of messages waiting, next to the area in the sidebar.
function useQueueCount(): number | null {
  const queue = useQuery({ queryKey: queueKey, queryFn: listQueue, meta: { slow: true }, refetchInterval: 60_000 })
  return queue.status === 'success' ? queue.data.total : null
}

// Mail waiting to be sent to other servers; administrators of some domains see what their domains send.
export const queueModule: PanelModule = {
  id: 'queue',
  get label() {
    return AREA.queue
  },
  basePath: '/queue',
  icon: SendIcon,
  group: 'main',
  page: () => import('./QueuePage.tsx').then((page) => page.QueuePage),
  useCount: useQueueCount,
}
