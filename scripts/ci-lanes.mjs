import { execFileSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';

const FRONTEND = /^(frontend\/|packages\/(product-ui|shared)\/)/;

export const LANES = {
  go: [/^backend\//, /^go\.work(\.sum)?$/, /^contracts\/session-start-interface\.json$/, /^frontend\/src\/api\/schema\.ts$/, /^package(-lock)?\.json$/, /^\.github\/scripts\/go-test-parallel\.sh$/],
  'cli-e2e': [/^backend\//, /^test\/cli\//],
  frontend: [FRONTEND, /^scripts\/runtime\//, /^runtime\/acp\//],
  boundary: [FRONTEND, /^backend\/internal\/httpd\//],
  'product-ui': [/^packages\/product-ui\//],
  config: [/^\.github\//, /^scripts\//, /^runtime\//],
};

export const FRONTEND_WORKFLOW_LANES = ['frontend', 'boundary', 'product-ui'];

const EVERY_LANE = /^(package(-lock)?\.json$|\.github\/(workflows|actions)\/|scripts\/ci-lanes\.mjs$)/;
const ALL_VITEST = /^(package(-lock)?\.json$|scripts\/runtime\/|runtime\/acp\/|frontend\/(package(-lock)?\.json|vite[^/]*\.ts|vitest[^/]*\.ts|tsconfig[^/]*\.json|src\/renderer\/test\/|scripts\/)|packages\/(product-ui|shared)\/)/;
const FILE_LIMIT = 3000;

export function pickLanes({ event, draft = false, base = 'main', fork = false, labels = [], files = [] }) {
  if (event === 'pull_request' && !draft && base !== 'main' && fork) {
    throw new Error(`This fork PR targets ${base}. CI cannot re-run it when it moves to main, so ci-ok stays red: target main and push again.`);
  }
  if (event === 'pull_request' && base !== 'main') {
    return { lanes: [], full: false, vitest: '' };
  }
  const full = event !== 'pull_request' || labels.includes('ci:full');
  const paths = files.flatMap(file => [file.filename, file.previous_filename].filter(Boolean));
  const every = full || files.length >= FILE_LIMIT || paths.some(path => EVERY_LANE.test(path));
  const hit = lane => paths.some(path => LANES[lane].some(rule => rule.test(path)));
  const lanes = Object.keys(LANES).filter(lane => every || hit(lane));
  return { lanes, full, vitest: vitestTarget(lanes, every || paths.some(path => ALL_VITEST.test(path)), files) };
}

function vitestTarget(lanes, all, files) {
  if (!lanes.includes('frontend')) return '';
  const related = files
    .filter(file => file.status !== 'removed' && file.filename.startsWith('frontend/'))
    .map(file => file.filename.slice('frontend/'.length));
  if (all || related.length === 0 || related.some(path => /\s/.test(path))) return 'all';
  return related.join(' ');
}

export function outputs(pick) {
  return [
    `lanes=${JSON.stringify(pick.lanes)}`,
    `frontend=${pick.lanes.some(lane => FRONTEND_WORKFLOW_LANES.includes(lane))}`,
    `full=${pick.full}`,
    `vitest=${pick.vitest}`,
  ].join('\n') + '\n';
}

function gh(...args) {
  return execFileSync('gh', args, { encoding: 'utf8', maxBuffer: 256 * 1024 * 1024 });
}

function readPullRequest(repo, number) {
  const pr = JSON.parse(gh('api', `repos/${repo}/pulls/${number}`));
  const files = gh('api', '--paginate', `repos/${repo}/pulls/${number}/files`, '--jq', '.[] | [.status, .filename, .previous_filename // ""] | @tsv')
    .split('\n')
    .filter(Boolean)
    .map(line => {
      const [status, filename, previous] = line.split('\t');
      return { status, filename, previous_filename: previous || undefined };
    });
  const fork = pr.head.repo?.full_name !== pr.base.repo.full_name;
  return { draft: pr.draft, base: pr.base.ref, fork, labels: pr.labels.map(label => label.name), files };
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  const event = process.env.GITHUB_EVENT_NAME;
  const input = event === 'pull_request' ? { event, ...readPullRequest(process.env.GITHUB_REPOSITORY, process.env.PR) } : { event };
  const pick = pickLanes(input);
  console.error(JSON.stringify({ ...input, files: input.files?.length, ...pick }));
  process.stdout.write(outputs(pick));
}
