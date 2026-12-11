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
        assertEquals(AllowedAreaState.INSIDE, insideResult.allowedAreaState)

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
        assertEquals(AllowedAreaState.OUTSIDE, outsideResult.allowedAreaState)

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
        assertEquals(AllowedAreaState.INACTIVE, noAllowed.allowedAreaState)

        val unknown = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(),
            zones = listOf(allowed),
            zoneStates = mapOf("school" to ZoneState(ZoneGeofence.STATE_UNKNOWN)),
            boosts = emptyList(),
        )
        assertTrue(unknown.hasAllowedAreas)
        assertFalse(unknown.insideAllowedArea)
        assertEquals(AllowedAreaState.UNKNOWN, unknown.allowedAreaState)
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

    @Test
    fun manualOverrideBypassesBatteryAndSafetyCap() {
        val override = ManualOverride(15, 30, Instant.parse("2026-11-23T14:15:00Z"))
        val cap = SafetyCap(true, 30, 60)
        val selection = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(override = override, cap = cap),
            zones = listOf(zone(id = "school", allowed = true)),
            zoneStates = mapOf("school" to ZoneState(ZoneGeofence.STATE_OUTSIDE)),
            boosts = emptyList(),
        )
        val effective = finalizePolicy(selection, batteryPercent = 5, charging = false)
        assertEquals(PolicySource.MANUAL, effective.source)
        assertEquals(15, effective.locationIntervalSeconds)
        assertEquals(30, effective.syncIntervalSeconds)
        assertFalse(effective.safetyCapApplied)
        assertEquals(override.overrideUntil, effective.overrideUntil)
    }

    @Test
    fun batteryMultipliersApplyToAutomaticPolicies() {
        val selection = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(listOf(schedule("school", location = 10, sync = 30))),
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
        )
        val effective = finalizePolicy(selection, batteryPercent = 25, charging = false)
        assertEquals(20, effective.locationIntervalSeconds)
        assertEquals(60, effective.syncIntervalSeconds)
    }

    @Test
    fun safetyCapShortensOnlyOutsideAllowedAreas() {
        val cap = SafetyCap(true, 30, 60)
        val base = TrackerConfig(
            locationIntervalSeconds = 1800,
            syncIntervalSeconds = 3600,
            safetyCap = cap,
        )
        val allowed = zone(id = "school", allowed = true)
        val outsideSelection = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = base,
            zones = listOf(allowed),
            zoneStates = mapOf("school" to ZoneState(ZoneGeofence.STATE_OUTSIDE)),
            boosts = emptyList(),
        )
        val outside = finalizePolicy(outsideSelection, batteryPercent = 100, charging = false)
        assertEquals(30, outside.locationIntervalSeconds)
        assertEquals(60, outside.syncIntervalSeconds)
        assertTrue(outside.safetyCapApplied)

        val insideSelection = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = base,
            zones = listOf(allowed),
            zoneStates = mapOf("school" to ZoneState(ZoneGeofence.STATE_INSIDE)),
            boosts = emptyList(),
        )
        val inside = finalizePolicy(insideSelection, batteryPercent = 100, charging = false)
        assertEquals(1800, inside.locationIntervalSeconds)
        assertEquals(3600, inside.syncIntervalSeconds)
        assertFalse(inside.safetyCapApplied)

        val noAllowedSelection = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = base,
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
        )
        val noAllowed = finalizePolicy(noAllowedSelection, batteryPercent = 100, charging = false)
        assertEquals(1800, noAllowed.locationIntervalSeconds)
        assertFalse(noAllowed.safetyCapApplied)
    }

    @Test
    fun nextPolicyChangeFindsTheNextScheduleStart() {
        val result = nextPolicyChange(
            now = Instant.parse("2026-11-23T13:00:00Z"),
            zone = prague,
            config = config(listOf(schedule("school"))),
            boosts = emptyList(),
        )
        assertEquals(Instant.parse("2026-11-23T13:45:00Z"), result?.first)
        assertEquals("schedule_start", result?.second)
    }

    @Test
    fun nextPolicyChangePrefersAnEarlierOverrideExpiry() {
        val override = ManualOverride(15, 30, Instant.parse("2026-11-23T13:30:00Z"))
        val result = nextPolicyChange(
            now = Instant.parse("2026-11-23T13:00:00Z"),
            zone = prague,
            config = config(listOf(schedule("school")), override),
            boosts = emptyList(),
        )
        assertEquals(Instant.parse("2026-11-23T13:30:00Z"), result?.first)
        assertEquals("override_end", result?.second)
    }

    @Test
    fun nextPolicyChangeDoesNotAddADailyWakeWithoutSchedules() {
        val result = nextPolicyChange(
            now = Instant.parse("2026-11-23T13:00:00Z"),
            zone = prague,
            config = config(),
            boosts = emptyList(),
        )
        assertNull(result)
    }

    @Test
    fun expiredOverrideDoesNotApply() {
        val override = ManualOverride(15, 30, Instant.parse("2026-11-23T13:00:00Z"))
        val result = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = config(override = override),
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
        )
        assertEquals(PolicySource.BASE, result.source)
        assertNull(result.overrideUntil)
    }

    @Test
    fun missingZoneCacheFailsClosedForTheSafetyCap() {
        val cap = SafetyCap(true, 30, 60)
        val base = TrackerConfig(
            locationIntervalSeconds = 1800,
            syncIntervalSeconds = 3600,
            safetyCap = cap,
        )
        val selection = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = base,
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
            zoneCacheLoaded = false,
        )
        assertTrue(selection.hasAllowedAreas)
        assertFalse(selection.insideAllowedArea)
        val effective = finalizePolicy(selection, batteryPercent = 100, charging = false)
        assertEquals(30, effective.locationIntervalSeconds)
        assertTrue(effective.safetyCapApplied)
    }

    @Test
    fun urgentPoliciesStillRequestALocationAtLowBattery() {
        val manual = EffectivePolicy(
            15, 30, PolicySource.MANUAL, null, null, true, false, false, null, null, null
        )
        val capped = manual.copy(manual = false, source = PolicySource.BASE, safetyCapApplied = true)
        val normal = manual.copy(manual = false, source = PolicySource.BASE, safetyCapApplied = false)
        assertTrue(shouldRequestLocationAtLowBattery(manual))
        assertTrue(shouldRequestLocationAtLowBattery(capped))
        assertFalse(shouldRequestLocationAtLowBattery(normal))
    }

    @Test
    fun lowBatteryMultiplierStillObeysTheSafetyCap() {
        val cap = SafetyCap(true, 30, 60)
        val base = TrackerConfig(
            locationIntervalSeconds = 1800,
            syncIntervalSeconds = 3600,
            safetyCap = cap,
        )
        val selection = selectPolicy(
            now = Instant.parse("2026-11-23T13:45:00Z"),
            zone = prague,
            config = base,
            zones = listOf(zone(id = "school", allowed = true)),
            zoneStates = mapOf("school" to ZoneState(ZoneGeofence.STATE_OUTSIDE)),
            boosts = emptyList(),
        )
        val effective = finalizePolicy(selection, batteryPercent = 25, charging = false)
        assertEquals(30, effective.locationIntervalSeconds)
        assertEquals(60, effective.syncIntervalSeconds)
        assertTrue(effective.safetyCapApplied)
    }

    @Test
    fun dstGapUsesTheFirstValidInstant() {
        val schedule = schedule(
            "dst",
            days = setOf(7),
            startMinute = 2 * 60 + 30,
            endMinute = 3 * 60 + 30,
        )
        assertTrue(schedule.isActiveAt(Instant.parse("2026-03-29T01:00:00Z"), prague))
    }

    @Test
    fun dstOverlapUsesTheEarlierOccurrence() {
        val schedule = schedule(
            "dst",
            days = setOf(7),
            startMinute = 2 * 60 + 30,
            endMinute = 3 * 60 + 30,
        )
        assertTrue(schedule.isActiveAt(Instant.parse("2026-10-25T01:00:00Z"), prague))
    }

    @Test
    fun transitionPlannerForcesAFasterPolicyAndOverrideStart() {
        val faster = EffectivePolicy(
            1800, 1800, PolicySource.SCHEDULE, "s", null, false, true, false, null, null, null
        )
        val fasterDecision = PolicyTransitionPlanner.decide(3600, 3600, null, faster)
        assertTrue(fasterDecision.forceLocation)
        assertTrue(fasterDecision.forceUpload)

        val slower = faster.copy(locationIntervalSeconds = 3600, syncIntervalSeconds = 3600)
        assertFalse(PolicyTransitionPlanner.decide(1800, 1800, null, slower).forceLocation)

        val override = slower.copy(
            source = PolicySource.MANUAL,
            manual = true,
            overrideUntil = Instant.parse("2026-11-23T14:15:00Z"),
        )
        val overrideDecision = PolicyTransitionPlanner.decide(60, 60, null, override)
        assertTrue(overrideDecision.forceLocation)
        assertTrue(overrideDecision.forceUpload)
    }

    @Test
    fun finalizePopulatesTheNextChangeFields() {
        val config = config(listOf(schedule("school")))
        val now = Instant.parse("2026-11-23T13:00:00Z")
        val selection = selectPolicy(
            now = now,
            zone = prague,
            config = config,
            zones = emptyList(),
            zoneStates = emptyMap(),
            boosts = emptyList(),
        )
        val next = nextPolicyChange(now, prague, config, emptyList())
        val effective = finalizePolicy(selection, batteryPercent = 100, charging = false, nextChange = next)
        assertEquals(next?.first, effective.nextChangeAt)
        assertEquals(next?.second, effective.nextChangeReason)
    }
}
