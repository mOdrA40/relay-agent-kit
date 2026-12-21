import http from 'k6/http';
import exec from 'k6/execution';
import { Counter, Trend } from 'k6/metrics';

const input = JSON.parse(open(__ENV.RELAY_BENCH_KEYS));
const address = __ENV.RELAY_BENCH_ADDR;
if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(address)) throw new Error('expected loopback fixture');
const rate = Number(__ENV.RELAY_BENCH_RATE);
const warmup = Number(__ENV.RELAY_BENCH_WARMUP);
const duration = Number(__ENV.RELAY_BENCH_DURATION);
const accepted = new Counter('relay_accepted');
const measured = new Counter('relay_measured_accepted');
const limited = new Counter('relay_measured_limited');
const errors = new Counter('relay_measured_errors');
const latency = new Trend('relay_publish_ms', true);
const size = Number(__ENV.RELAY_BENCH_PAYLOAD);
const prefix = '{"type":"bench.created","data":{"content":"';
const suffix = '"}}';
const body = prefix + 'x'.repeat(size - prefix.length - suffix.length) + suffix;
// Reserve one second of arrivals and allow a second of temporary headroom.
const vus = Math.max(20, rate);
export const options = {
  discardResponseBodies: true,
  summaryTrendStats: ['p(50)', 'p(95)', 'p(99)'],
  // Include the measurement-phase counter in the JSON summary without
  // treating load-generator drops as a test-process error.
  thresholds: { 'dropped_iterations{scenario:measure}': ['count>=0'] },
  scenarios: {
    warmup: {executor: 'constant-arrival-rate', rate, timeUnit: '1s', duration: warmup+'s', preAllocatedVUs: vus, gracefulStop: '0s'},
    measure: {executor: 'constant-arrival-rate', rate, timeUnit: '1s', startTime: warmup+'s', duration: duration+'s', preAllocatedVUs: vus, maxVUs: 2*vus, gracefulStop: '6s'},
  },
};
export default function () {
  const sequence = exec.scenario.iterationInTest;
  const phase = exec.scenario.name;
  const response = http.post(address+'/v1/events', body, {
    timeout: '6s',
    redirects: 0,
    headers: {'Content-Type': 'application/json', Authorization: 'Bearer '+input[sequence % input.length],
      'Idempotency-Key': phase+'-'+sequence},
  });
  if (response.status === 202) accepted.add(1);
  if (phase === 'measure') {
    measured.add(response.status === 202 ? 1 : 0);
    limited.add(response.status === 429 ? 1 : 0);
    errors.add(response.status === 202 || response.status === 429 ? 0 : 1);
    if (response.status === 202) latency.add(response.timings.duration);
  }
}
