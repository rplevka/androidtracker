package org.kidstracker.client

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant
import java.time.ZoneId

class PolicyResolverTest {
    private val prague = ZoneId.of("Europe/Prague")

    private fun schedule(
        id: String,
        days: Set<Int> = setOf(1, 2, 3, 4, 5),
        startMinute: Int = 14 * 60 + 45,
        endMinute: Int = 15 * 60 + 30,
        priority: Int = 10,
        location: Int = 10,
        sync: Int = 30,
    ) = Schedule(id, id, true, days, startMinute, endMinute, priority, location, sync)

    private fun zone(
        id: String = "zone",
        priority: Int = 0,
        allowed: Boolean = false,
        steady: ZoneSteadyState = ZoneSteadyState(),
    ) = TrackerZone(
        id = id,
        name = id,
        priority = priority,
        polygons = emptyList(),
        allowedArea = allowed,
        steadyState = steady,
    )

    private fun config(
        schedules: List<Schedule> = emptyList(),
        override: ManualOverride? = null,
        cap: SafetyCap? = null,
    ) = TrackerConfig(
        locationIntervalSeconds = 60,
        syncIntervalSeconds = 60,
        schedules = schedules,
        manualOverride = override,
        safetyCap = cap,
    )

    @Test
    fun basePolicyWhenNothingElseApplies() {
        val result = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(),
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
        )
        assertEquals(PolicySource.BASE, result.source)
        assertEquals(60, result.locationIntervalSeconds)
        assertEquals(60, result.syncIntervalSeconds)
    }

    @Test
    fun weekdayScheduleIsActiveFromStartInclusiveToEndExclusive() {
        val school = schedule("school")
        val atStart = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(listOf(school)),
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
        )
        assertEquals(PolicySource.SCHEDULE, atStart.source)
        assertEquals("school", atStart.activeScheduleId)

        val atEnd = selectPolicy(
            now = Instant.parse("2026-11-23T14:30:00Z"),
            zone = prague,
            config = config(listOf(school)),
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
        )
        assertEquals(PolicySource.BASE, atEnd.source)
    }

    @Test
    fun crossMidnightScheduleUsesTheStartDay() {
        val night = schedule("night", days = setOf(5), startMinute = 22 * 60, endMinute = 2 * 60)
        assertTrue(night.isActiveAt(Instant.parse("2026-11-27T21:00:00Z"), prague))
        assertTrue(night.isActiveAt(Instant.parse("2026-11-28T00:00:00Z"), prague))
        assertFalse(night.isActiveAt(Instant.parse("2026-11-28T22:00:00Z"), prague))
    }

    @Test
    fun higherPriorityScheduleWins() {
        val low = schedule("low", priority = 10, location = 10)
        val high = schedule("high", priority = 20, location = 60, sync = 60)
        val result = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(listOf(low, high)),
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
        )
        assertEquals("high", result.activeScheduleId)
    }

    @Test
    fun equalPriorityChoosesShorterLocationThenSyncThenId() {
        val shorterLocation = schedule("b", location = 10, sync = 60)
        val longerLocation = schedule("a", location = 30, sync = 30)
        val locationResult = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(listOf(shorterLocation, longerLocation)),
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
        )
        assertEquals("b", locationResult.activeScheduleId)

        val shorterSync = schedule("c", location = 10, sync = 30)
        val syncResult = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(listOf(shorterLocation, shorterSync)),
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
        )
        assertEquals("c", syncResult.activeScheduleId)

        val idA = schedule("a", location = 10, sync = 30)
        val idB = schedule("b", location = 10, sync = 30)
        val idResult = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(listOf(idB, idA)),
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
        )
        assertEquals("a", idResult.activeScheduleId)
    }

    @Test
    fun manualOverrideWinsOverSchedulesAndBoosts() {
        val override = ManualOverride(15, 30, Instant.parse("2026-11-23T14:15:00Z"))
        val boost = ActiveBoost("zone", 100, 5, 10, Instant.parse("2026-11-23T14:30:00Z"))
        val result = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(listOf(schedule("school")), override),
            zones = listOf(zone()),
            zoneStates = mapOf("zone" to ZoneState(ZoneGeofence.STATE_INSIDE)),
            boosts = listOf(boost),
        )
        assertEquals(PolicySource.MANUAL, result.source)
        assertTrue(result.manual)
        assertEquals(15, result.locationIntervalSeconds)
        assertEquals(30, result.syncIntervalSeconds)
    }

    @Test
    fun activeBoostWinsOverSchedule() {
        val boost = ActiveBoost("zone", 5, 20, 40, Instant.parse("2026-11-23T14:30:00Z"))
        val result = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(listOf(schedule("school"))),
            zones = listOf(zone()),
            zoneStates = mapOf("zone" to ZoneState(ZoneGeofence.STATE_INSIDE)),
            boosts = listOf(boost),
        )
        assertEquals(PolicySource.ZONE_BOOST, result.source)
        assertEquals(20, result.locationIntervalSeconds)
        assertEquals(40, result.syncIntervalSeconds)
    }

    @Test
    fun zoneSteadyStateAppliesOnlyWithoutASchedule() {
        val steadyZone = zone(
            id = "home",
            steady = ZoneSteadyState("custom", 15, 45),
        )
        val steadies = mapOf("home" to ZoneState(ZoneGeofence.STATE_INSIDE))
        val withoutSchedule = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(),
            zones = listOf(steadyZone),
            zoneStates = steadies,
            boosts = emptyList(),
        )
        assertEquals(PolicySource.ZONE_STEADY, withoutSchedule.source)
        assertEquals(15, withoutSchedule.locationIntervalSeconds)

        val withSchedule = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(listOf(schedule("school"))),
            zones = listOf(steadyZone),
            zoneStates = steadies,
            boosts = emptyList(),
        )
        assertEquals(PolicySource.SCHEDULE, withSchedule.source)
    }

    @Test
    fun allowedAreaRequiresAnAllowedZoneContainingTheDevice() {
        val allowed = zone(id = "school", allowed = true)
        val inside = mapOf("school" to ZoneState(ZoneGeofence.STATE_INSIDE))
        val outside = mapOf("school" to ZoneState(ZoneGeofence.STATE_OUTSIDE))

        val insideResult = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(),
            zones = listOf(allowed),
            zoneStates = inside,
            boosts = emptyList(),
        )
        assertTrue(insideResult.hasAllowedAreas)
        assertTrue(insideResult.insideAllowedArea)

        val outsideResult = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(),
            zones = listOf(allowed),
            zoneStates = outside,
            boosts = emptyList(),
        )
        assertTrue(outsideResult.hasAllowedAreas)
        assertFalse(outsideResult.insideAllowedArea)

        val noAllowed = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(),
            zones = listOf(zone(id = "home")),
            zoneStates = mapOf("home" to ZoneState(ZoneGeofence.STATE_INSIDE)),
            boosts = emptyList(),
        )
        assertFalse(noAllowed.hasAllowedAreas)
        assertFalse(noAllowed.insideAllowedArea)
    }

    @Test
    fun sameInstantSelectsDifferentSchedulesInDifferentZones() {
        val morning = schedule("morning", startMinute = 8 * 60, endMinute = 9 * 60)
        val instant = Instant.parse("2026-11-23T07:30:00Z")
        assertTrue(morning.isActiveAt(instant, ZoneId.of("Europe/Prague")))
        assertFalse(morning.isActiveAt(instant, ZoneId.of("Europe/London")))
    }

    @Test
    fun safetyCapIsCarriedIntoTheSelection() {
        val cap = SafetyCap(true, 30, 60)
        val result = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(cap = cap),
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
        )
        assertEquals(cap, result.safetyCap)
        assertNull(result.activeScheduleId)
    }
}
