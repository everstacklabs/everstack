import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { CreateAnnotationQueuePage } from '@/components/evaluations/create-annotation-queue-page'
import { EvaluationsGate } from '@/components/evaluations/overview-controls'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading } from '@/components/layout/shell/toolbar-controls'

export const Route=createFileRoute('/evaluations/annotation-queues_/new')({
 validateSearch:z.object({example:z.string().optional(),trace:z.string().optional(),
 comparison:z.string().optional(),scorer:z.string().optional(),rule:z.string().optional(),days:z.coerce.number().int().optional().catch(undefined)}),
 component:NewQueue,
})

function NewQueue(){
 const search=Route.useSearch()
 const selection=search.comparison?{comparisonId:search.comparison,scorerId:search.scorer}:search.rule&&search.scorer?{trafficRuleId:search.rule,scorerId:search.scorer,days:search.days??7}:undefined
 return <EvaluationsGate>
   <PageToolbar><DetailHeading backTo="/evaluations/annotation-queues" backLabel="Review" title="New queue"/></PageToolbar>
   <CreateAnnotationQueuePage scorerId={search.scorer} selection={selection} exampleId={search.example} traceId={search.example?undefined:search.trace}/>
 </EvaluationsGate>
}
