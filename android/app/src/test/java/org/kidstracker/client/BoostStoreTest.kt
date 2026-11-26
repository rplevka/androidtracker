package org.kidstracker.client

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class BoostStoreTest {
    private fun zone(
        enter: ZoneBoost = ZoneBoost(enabled = true, seconds = 600, locationIntervalSeconds = 10, syncIntervalSeconds = 30),
        exit: ZoneBoost = ZoneBoost(enabled = true, seconds = 300, locationIntervalSeconds = 20, syncIntervalSeconds = 40),
        cooldown: Int = 300,
    ) = TrackerZone(
        id = "school",
        name = "School",
        priority = 20,
        polygons = emptyList(),
        onEnter = enter,
        onExit = exit,
        cooldownSeconds = cooldown,
    )

    @Test
    fun directionsSelectTheirOwnBoost() {
        val zone = zone()
        assertEquals(10, BoostPlanner.boostFor(zone, ZoneGeofence.EVENT_ENTER)?.locationIntervalSeconds)
        assertEquals(20, BoostPlanner.boostFor(zone, ZoneGeofence.EVENT_EXIT)?.locationIntervalSeconds)
        assertNull(BoostPlanner.boostFor(zone, "other"))
    }

    @Test
    fun disabledBoostDoesNotStart() {
        val zone = zone(enter = ZoneBoost(enabled = false))
        assertNull(BoostPlanner.boostFor(zone, ZoneGeofence.EVENT_ENTER))
    }

    @Test
    fun cooldownSuppressesOnlyUntilItExpires() {
        assertTrue(BoostPlanner.shouldStart(null, cooldownSeconds = 300, nowMillis = 1_000L))
        assertFalse(BoostPlanner.shouldStart(1_000L, cooldownSeconds = 300, nowMillis = 150_000L))
        assertTrue(BoostPlanner.shouldStart(1_000L, cooldownSeconds = 300, nowMillis = 301_000L))
        assertTrue(BoostPlanner.shouldStart(1_000L, cooldownSeconds = 0, nowMillis = 1_001L))
    }

    @Test
    fun boostDeadlineUsesTheConfiguredSeconds() {
        val boost = ZoneBoost(enabled = true, seconds = 600)
        assertEquals(601_000L, BoostPlanner.untilMillis(1_000L, boost))
    }

    @Test
    fun activeFilterDropsExpiredBoosts() {
        val active = BoostPlanner.active(
            listOf(
                StoredBoost("school", ZoneGeofence.EVENT_ENTER, 20, 10, 30, 2_000L, 1_000L),
                StoredBoost("school", ZoneGeofence.EVENT_EXIT, 20, 10, 30, 500L, 100L),
            ),
            nowMillis = 1_000L,
        )
        assertEquals(1, active.size)
        assertEquals(ZoneGeofence.EVENT_ENTER, active[0].direction)
    }

    @Test
    fun storedBoostConvertsToAnActiveBoost() {
        val stored = StoredBoost("school", ZoneGeofence.EVENT_EXIT, 20, 20, 40, 601_000L, 1_000L)
        val active = stored.toActiveBoost()
        assertEquals("school", active.zoneId)
        assertEquals(20, active.priority)
        assertEquals(20, active.locationIntervalSeconds)
        assertEquals(40, active.syncIntervalSeconds)
        assertEquals(601_000L, active.until.toEpochMilli())
    }
}
