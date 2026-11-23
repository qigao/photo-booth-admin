import { miniappPreflight } from './miniapp-preflight.js';

if (process.argv.length > 2) {
  console.error('Usage: node --env-file=<server environment file> --import tsx tools/miniapp-preflight-cli.ts');
  process.exitCode = 2;
} else {
  const report = miniappPreflight(process.env);
  console.log(JSON.stringify(report, null, 2));
  process.exitCode = report.configurationValid ? 0 : 1;
}
