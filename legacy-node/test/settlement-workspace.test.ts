import { test } from 'node:test';
import assert from 'node:assert/strict';
import { settlementContext, settlementPage } from '../src/settlement-routes.js';

test('settlement workspace query rejects ambiguous filters and bounds each independent page',()=>{
 const context=settlementContext({view:'cases',source:'simulation',status:'draft',caseStatus:'open',page:'2',casePage:'3',pageSize:'10',returnTo:'https://evil.test',case:'detail'});
 assert.equal(context.view,'cases');assert.equal(context.pageSize,'10');assert.equal(context.casePage,'3');assert.equal(context.page,'2');
 assert.equal('returnTo' in context,false);assert.equal('case' in context,false);
 for(const input of [{view:'unknown'},{status:'unknown'},{caseStatus:'unknown'},{pageSize:'100'},{page:'1.5'},{page:'0'},{casePage:['1','2']},{from:'2026-02-30'},{locationId:['a','b']},{'page[0]':'1'},{case:['one','two']},{from:'0',to:'2026-09-11'}])assert.throws(()=>settlementContext(input));
});
test('display pagination is deterministic, bounded and never changes complete input',()=>{
 const rows=Array.from({length:26},(_,id)=>({id})),before=structuredClone(rows);
 const second=settlementPage(rows,'2','10');assert.deepEqual(second.rows.map(x=>x.id),[10,11,12,13,14,15,16,17,18,19]);assert.equal(second.total,26);assert.equal(second.pages,3);
 assert.deepEqual(rows,before);assert.throws(()=>settlementPage(rows,'4','10'));assert.equal(settlementPage([],'1','25').pages,1);
});
