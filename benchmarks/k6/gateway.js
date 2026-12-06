import http from 'k6/http';
import { check } from 'k6';
import { Counter, Trend } from 'k6/metrics';

const successfulRequests = new Counter('successful_requests');
const rejectedRequests = new Counter('rejected_requests');
const unexpectedFailures = new Counter('unexpected_failures');

const successfulLatency = new Trend(
    'successful_latency',
    true
);

export const options = {
    summaryTrendStats: [
        'avg',
        'min',
        'med',
        'max',
        'p(95)',
        'p(99)',
    ],
};

const url =
    'http://127.0.0.1:8080/v1/chat/completions';

const payload = JSON.stringify({
    model: 'llama3.2',
    messages: [
        {
            role: 'user',
            content: 'Explain TCP',
        },
    ],
    stream: false,
});

const params = {
    headers: {
        'Content-Type': 'application/json',
    },
    timeout: '10s',
};

export default function () {
    const response = http.post(url, payload, params);

    if (response.status === 200) {
        successfulRequests.add(1);
        successfulLatency.add(response.timings.duration);

        check(response, {
            'request ID present': (r) =>
                Boolean(r.headers['X-Request-Id']),

            'correct token usage': (r) => {
                try {
                    return r.json('usage.total_tokens') === 108;
                } catch (_) {
                    return false;
                }
            },
        });
    } else if (response.status === 503) {
        rejectedRequests.add(1);
    } else {
        unexpectedFailures.add(1);
    }
}
