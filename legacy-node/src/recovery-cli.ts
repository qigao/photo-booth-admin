import { backupDatabase, restoreDatabase, inspectDatabase } from './recovery.js';
const [action,source,target,...extra]=process.argv.slice(2);
try {
  if(extra.length||!source||!['backup','restore','inspect'].includes(action??'')||(action!=='inspect'&&!target)||(action==='inspect'&&target))throw new Error('Usage: recovery backup <database> <new-bundle-directory> | restore <bundle-directory> <new-database> | inspect <database>');
  const result=action==='backup'?await backupDatabase(source,target!):action==='restore'?await restoreDatabase(source,target!):inspectDatabase(source);
  console.log(JSON.stringify({action,schema:result.schema,tables:Object.keys(result.tables).length,verified:true}));
} catch(error){console.error(error instanceof Error?error.message:'Recovery operation failed');process.exitCode=1;}
