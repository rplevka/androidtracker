package org.kidstracker.client

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant

class TrackerConfigTest {
    @Test
    fun parsesPolicyFieldsAndDefaultsMissingOnes() {
        val full = JSONObject(
            """
            {"enabled":true,"location_interval_seconds":10,"sync_interval_seconds":30,
             "schedules":[{"id":"s1","name":"School pickup","enabled":true,"days":[1,2,3,4,5],
               "start":"14:45","end":"15:30","priority":10,
               "location_interval_seconds":10,"sync_interval_seconds":30}],
             "safety_cap":{"enabled":true,"location_interval_seconds":30,"sync_interval_seconds":60},
             "manual_override":{"location_interval_seconds":15,"sync_interval_seconds":30,
               "override_until":"2026-11-26T14:15:00Z"},
             "policy_capabilities":["schedules","manual_override"]}
            """.trimIndent()
        )
        val config = parseTrackerConfig(full)
        assertEquals(1, config.schedules.size)
        assertEquals(14 * 60 + 45, config.schedules[0].startMinute)
        assertEquals(15 * 60 + 30, config.schedules[0].endMinute)
        assertEquals(setOf(1, 2, 3, 4, 5), config.schedules[0].days)
        assertEquals(30, config.safetyCap?.locationIntervalSeconds)
        assertEquals(Instant.parse("2026-11-26T14:15:00Z"), config.manualOverride?.overrideUntil)
        assertEquals(listOf("schedules", "manual_override"), config.policyCapabilities)

        val old = parseTrackerConfig(JSONObject("""{"enabled":true,"location_interval_seconds":60,"sync_interval_seconds":60,"version":3}"""))
        assertTrue(old.schedules.isEmpty())
        assertNull(old.safetyCap)
        assertNull(old.manualOverride)
        assertTrue(old.policyCapabilities.isEmpty())
    }

    @Test
    fun rejectsAZeroLengthSchedule() {
        val json = JSONObject(
            """
            {"schedules":[{"id":"bad","days":[1],"start":"14:45","end":"14:45",
              "location_interval_seconds":10,"sync_interval_seconds":30}]}
            """.trimIndent()
        )
        assertTrue(parseTrackerConfig(json).schedules.isEmpty())
    }

    @Test
    fun roundTripsPolicyFields() {
        val config = TrackerConfig(
            schedules = listOf(
                Schedule("s1", "Night", true, setOf(1), 22 * 60, 2 * 60, 5, 60, 120)
            ),
            safetyCap = SafetyCap(true, 30, 60),
            manualOverride = ManualOverride(15, 30, Instant.parse("2026-11-26T14:15:00Z")),
            policyCapabilities = listOf("schedules", "manual_override"),
        )
        val reparsed = parseTrackerConfig(config.toJson())
        assertEquals(config.schedules, reparsed.schedules)
        assertEquals(config.safetyCap, reparsed.safetyCap)
        assertEquals(config.manualOverride, reparsed.manualOverride)
        assertEquals(config.policyCapabilities, reparsed.policyCapabilities)
    }
}
