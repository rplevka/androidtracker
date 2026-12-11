package org.kidstracker.client

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant

class PolicyTelemetryTest {
    private fun policy(
        source: PolicySource = PolicySource.SCHEDULE,
        activeScheduleId: String? = "schedule-1",
        activeZoneId: String? = null,
        overrideUntil: Instant? = null,
        nextChangeAt: Instant? = null,
        nextChangeReason: String? = null,
        safetyCapApplied: Boolean = false,
        allowedAreaState: AllowedAreaState = AllowedAreaState.INSIDE,
    ) = EffectivePolicy(
        locationIntervalSeconds = 10,
        syncIntervalSeconds = 30,
        source = source,
        activeScheduleId = activeScheduleId,
        activeZoneId = activeZoneId,
        manual = source == PolicySource.MANUAL,
        insideAllowedArea = allowedAreaState == AllowedAreaState.INSIDE,
        allowedAreaState = allowedAreaState,
        safetyCapApplied = safetyCapApplied,
        overrideUntil = overrideUntil,
        nextChangeAt = nextChangeAt,
        nextChangeReason = nextChangeReason,
    )

    @Test
    fun policyFieldsAreOmittedWhenTheBackendDoesNotAdvertiseCapabilities() {
        assertNull(DeviceTelemetry.policyJson(policy(), emptyList()))
        assertNull(DeviceTelemetry.policyJson(policy(), listOf("unrelated")))
    }

    @Test
    fun omitsAllowedAreaStateWhenTheBackendDoesNotAdvertiseIt() {
        val json = DeviceTelemetry.policyJson(
            policy(allowedAreaState = AllowedAreaState.UNKNOWN),
            listOf("zones_v2"),
        )
        requireNotNull(json)
        assertFalse(json.has("allowed_area_state"))
    }

    @Test
    fun serializesTheEffectivePolicy() {
        val next = Instant.parse("2026-11-26T14:30:00Z")
        val json = DeviceTelemetry.policyJson(
            policy(nextChangeAt = next, nextChangeReason = "schedule_end", safetyCapApplied = true),
            listOf("schedules", "manual_override", "allowed_area_state"),
        )
        requireNotNull(json)
        assertEquals("schedule", json.getString("effective_policy_source"))
        assertEquals(10, json.getInt("effective_location_interval_seconds"))
        assertEquals(30, json.getInt("effective_sync_interval_seconds"))
        assertEquals("schedule-1", json.getString("active_schedule_id"))
        assertFalse(json.has("active_zone_id"))
        assertTrue(json.getBoolean("inside_allowed_area"))
        assertEquals("inside", json.getString("allowed_area_state"))
        assertTrue(json.getBoolean("safety_cap_applied"))
        assertEquals(next.toString(), json.getString("next_policy_change_at"))
        assertEquals("schedule_end", json.getString("next_policy_change_reason"))
        assertEquals(3, json.getJSONArray("policy_capabilities").length())
    }

    @Test
    fun serializesUnknownAllowedAreaState() {
        val json = DeviceTelemetry.policyJson(
            policy(allowedAreaState = AllowedAreaState.UNKNOWN),
            listOf("zones_v2", "allowed_area_state"),
        )
        requireNotNull(json)
        assertEquals("unknown", json.getString("allowed_area_state"))
        assertFalse(json.getBoolean("inside_allowed_area"))
    }

    @Test
    fun serializesManualOverrideFields() {
        val until = Instant.parse("2026-11-26T14:15:00Z")
        val json = DeviceTelemetry.policyJson(
            policy(source = PolicySource.MANUAL, activeScheduleId = null, overrideUntil = until),
            listOf("manual_override"),
        )
        requireNotNull(json)
        assertEquals("manual", json.getString("effective_policy_source"))
        assertEquals(until.toString(), json.getString("manual_override_until"))
        assertFalse(json.has("active_schedule_id"))
    }

    @Test
    fun mergePolicyTelemetryLeavesAnOldBackendPayloadUntouched() {
        val base = JSONObject().put("config_version", 4)
        DeviceTelemetry.mergePolicyTelemetry(base, null)
        assertEquals(4, base.getInt("config_version"))
        assertFalse(base.has("effective_policy_source"))
    }

    @Test
    fun mergePolicyTelemetryCopiesTheGatedFields() {
        val base = JSONObject().put("config_version", 4)
        val policy = JSONObject().put("effective_policy_source", "base")
        DeviceTelemetry.mergePolicyTelemetry(base, policy)
        assertEquals("base", base.getString("effective_policy_source"))
        assertEquals(4, base.getInt("config_version"))
    }
}
