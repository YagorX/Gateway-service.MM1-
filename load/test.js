import http from 'k6/http';
import { Trend, Counter, Rate } from 'k6/metrics';
import { sleep } from 'k6';

const mode = __ENV.MODE || 'rr';
const baseUrl = __ENV.BASE_URL || 'http://localhost:8090/work';
const scenarioType = __ENV.SCENARIO || 'basic';
const configuredRate = Number(__ENV.RATE || 4);

const kindWeights = [
  { kind: 'light', threshold: 0.5 },
  { kind: 'medium', threshold: 0.8 },
  { kind: 'heavy', threshold: 1.0 },
];

const latencyByKind = {
  light: new Trend('latency_light'),
  medium: new Trend('latency_medium'),
  heavy: new Trend('latency_heavy'),
};

const requestsByKind = {
  light: new Counter('requests_light'),
  medium: new Counter('requests_medium'),
  heavy: new Counter('requests_heavy'),
};

const errorsByKind = {
  light: new Rate('errors_light'),
  medium: new Rate('errors_medium'),
  heavy: new Rate('errors_heavy'),
};

export const options = scenarioType === 'step'
  ? {
      scenarios: {
        stress_load: {
          executor: 'ramping-arrival-rate',
          startRate: 2,
          timeUnit: '1s',
          preAllocatedVUs: 20,
          maxVUs: 100,
          stages: [
            { target: 2, duration: '10s' },
            { target: 4, duration: '10s' },
            { target: 6, duration: '10s' },
            { target: 8, duration: '10s' },
          ],
        },
      },
      thresholds: {
        http_req_failed: ['rate<0.05'],
        http_req_duration: ['p(95)<1200'],
      },
      summaryTrendStats: ['avg', 'min', 'med', 'max', 'p(90)', 'p(95)', 'p(99)'],
    }
  : {
      scenarios: {
        basic_load: {
          executor: 'constant-arrival-rate',
          rate: configuredRate,
          timeUnit: '1s',
          duration: __ENV.DURATION || '30s',
          preAllocatedVUs: 20,
          maxVUs: 100,
        },
      },
      thresholds: {
        http_req_failed: ['rate<0.05'],
        http_req_duration: ['p(95)<1200'],
      },
      summaryTrendStats: ['avg', 'min', 'med', 'max', 'p(90)', 'p(95)', 'p(99)'],
    };

function pickKind() {
  const value = Math.random();
  for (const item of kindWeights) {
    if (value <= item.threshold) {
      return item.kind;
    }
  }
  return 'medium';
}

export default function () {
  const kind = pickKind();
  const response = http.get(`${baseUrl}?kind=${kind}`, {
    headers: {
      'X-Request-Type': kind,
    },
    tags: { mode, kind },
  });

  requestsByKind[kind].add(1);
  latencyByKind[kind].add(response.timings.duration);
  errorsByKind[kind].add(response.status >= 400);
  sleep(0.01);
}

export function handleSummary(data) {
  const out = {
    mode,
    baseUrl,
    scenario: scenarioType,
    configuredRate,
    requestMix: {
      light: 0.5,
      medium: 0.3,
      heavy: 0.2,
    },
    metrics: {
      http_reqs: data.metrics.http_reqs,
      http_req_duration: data.metrics.http_req_duration,
      http_req_failed: data.metrics.http_req_failed,
      iteration_duration: data.metrics.iteration_duration,
      vus_max: data.metrics.vus_max,
      latency_light: data.metrics.latency_light,
      latency_medium: data.metrics.latency_medium,
      latency_heavy: data.metrics.latency_heavy,
      requests_light: data.metrics.requests_light,
      requests_medium: data.metrics.requests_medium,
      requests_heavy: data.metrics.requests_heavy,
      errors_light: data.metrics.errors_light,
      errors_medium: data.metrics.errors_medium,
      errors_heavy: data.metrics.errors_heavy,
    },
  };

  const filename = scenarioType === 'step'
    ? `summary_${mode}_stress.json`
    : `summary_${mode}_basic_${configuredRate}.json`;

  return {
    stdout: '',
    [filename]: JSON.stringify(out, null, 2),
  };
}
