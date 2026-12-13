'use strict';
const assert = require('node:assert/strict');
const { test } = require('node:test');
const {donationDue} = require('./donations.js');

test('donation reminder only once per calendar month across browsers',()=>{
 assert.equal(donationDue({donation_popup_enabled:true,last_donation_month:''},'2026-11'),true);
 assert.equal(donationDue({donation_popup_enabled:true,last_donation_month:'2026-11'},'2026-11'),false);
 assert.equal(donationDue({donation_popup_enabled:true,last_donation_month:'2026-10'},'2026-11'),true);
 assert.equal(donationDue({donation_popup_enabled:false,last_donation_month:'2026-10'},'2026-11'),false);
 assert.equal(donationDue({},'garbage'),false);
});
