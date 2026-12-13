'use strict';
const assert = require('node:assert/strict');
const { isStatReminderDue } = require('./telemetry-reminder.js');

assert.equal(isStatReminderDue({ enabled: false, last_reminder_month: '' }, '2026-11'), true);
assert.equal(isStatReminderDue({ enabled: false, last_reminder_month: '2026-11' }, '2026-11'), false);
assert.equal(isStatReminderDue({ enabled: false, statistics_popup_enabled: false, last_reminder_month: '2026-10' }, '2026-11'), false);
assert.equal(isStatReminderDue({ enabled: false, statistics_popup_enabled: true, last_reminder_month: '2026-10' }, '2026-11'), true);
assert.equal(isStatReminderDue({ enabled: false, last_reminder_month: '2026-11' }, '2026-12'), true);
assert.equal(isStatReminderDue({ enabled: true, last_reminder_month: '' }, '2026-11'), false);
assert.equal(isStatReminderDue({}, '2026-11'), false);
assert.equal(isStatReminderDue(null, '2026-11'), false);
assert.equal(isStatReminderDue({ enabled: false }, 'invalid'), false);
console.log('OK reminder is opt-in-aware and once per month');
