package org.kidstracker.client

import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import kotlin.math.min

enum class PolicySource(val wire: String) {
    MANUAL("manual"),
    ZONE_BOOST("zone_boost"),
    SCHEDULE("schedule"),
    ZONE_STEADY("zone_steady"),
    BASE("base"),
}

enum class AllowedAreaState(val wire: String) {
    INSIDE("inside"),
    OUTSIDE("outside"),
    UNKNOWN("unknown"),
    INACTIVE("inactive"),
}

data class ActiveBoost(
    val zoneId: String,
    val priority: Int,
    val locationIntervalSeconds: Int,
    val syncIntervalSeconds: Int,
    val until: Instant,
)

data class PolicySelection(
    val locationIntervalSeconds: Int,
    val syncIntervalSeconds: Int,
    val source: PolicySource,
    val activeScheduleId: String?,
    val activeZoneId: String?,
    val manual: Boolean,
    val insideAllowedArea: Boolean,
    val hasAllowedAreas: Boolean,
    val safetyCap: SafetyCap?,
    val overrideUntil: Instant?,
    val allowedAreaState: AllowedAreaState = AllowedAreaState.UNKNOWN,
)

fun Schedule.isActiveAt(now: Instant, zone: ZoneId): Boolean {
    val local = now.atZone(zone)
    for (offset in 0..1) {
        val date = local.toLocalDate().minusDays(offset.toLong())
        if (date.dayOfWeek.value !in days) continue
        val start = boundaryInstant(date, startMinute, zone)
        val endDate = if (endMinute <= startMinute) date.plusDays(1) else date
        val end = boundaryInstant(endDate, endMinute, zone)
        if (!now.isBefore(start) && now.isBefore(end)) return true
    }
    return false
}

private fun boundaryInstant(date: LocalDate, minuteOfDay: Int, zone: ZoneId): Instant {
    val local = date.atTime(minuteOfDay / 60, minuteOfDay % 60)
    if (zone.rules.getValidOffsets(local).isEmpty()) {
        zone.rules.getTransition(local)?.let { return it.instant }
    }
    return local.atZone(zone).toInstant()
}

private fun resolveAllowedAreaState(
    allowedZones: List<TrackerZone>,
    zoneStates: Map<String, ZoneState>,
    zoneCacheLoaded: Boolean,
): AllowedAreaState {
    if (!zoneCacheLoaded) return AllowedAreaState.UNKNOWN
    if (allowedZones.isEmpty()) return AllowedAreaState.INACTIVE
    val states = allowedZones.map { zoneStates[it.id]?.state }
    return when {
        states.any { it == ZoneGeofence.STATE_INSIDE } -> AllowedAreaState.INSIDE
        states.all { it == ZoneGeofence.STATE_OUTSIDE } -> AllowedAreaState.OUTSIDE
        else -> AllowedAreaState.UNKNOWN
    }
}

fun selectPolicy(
    now: Instant,
    zone: ZoneId,
    config: TrackerConfig,
    zones: List<TrackerZone>,
    zoneStates: Map<String, ZoneState>,
    boosts: List<ActiveBoost>,
    zoneCacheLoaded: Boolean = true,
): PolicySelection {
    val allowedZones = zones.filter { it.allowedArea }
    // A missing or malformed cache must fail closed: treat the device as
    // outside allowed areas until the first successful zone load.
    val hasAllowedAreas = !zoneCacheLoaded || allowedZones.isNotEmpty()
    val allowedAreaState = resolveAllowedAreaState(allowedZones, zoneStates, zoneCacheLoaded)
    val insideAllowedArea = allowedAreaState == AllowedAreaState.INSIDE
    val cap = config.safetyCap

    val override = config.manualOverride?.takeIf { now.isBefore(it.overrideUntil) }
    if (override != null) {
        return PolicySelection(
            locationIntervalSeconds = override.locationIntervalSeconds,
            syncIntervalSeconds = override.syncIntervalSeconds,
            source = PolicySource.MANUAL,
            activeScheduleId = null,
            activeZoneId = null,
            manual = true,
            insideAllowedArea = insideAllowedArea,
            allowedAreaState = allowedAreaState,
            hasAllowedAreas = hasAllowedAreas,
            safetyCap = cap,
            overrideUntil = override.overrideUntil,
        )
    }

    val activeBoost = boosts
        .filter { it.until.isAfter(now) }
        .sortedWith(
            compareByDescending<ActiveBoost> { it.priority }
                .thenBy { it.locationIntervalSeconds }
                .thenBy { it.syncIntervalSeconds }
                .thenBy { it.zoneId }
        )
        .firstOrNull()
    if (activeBoost != null) {
        return PolicySelection(
            locationIntervalSeconds = activeBoost.locationIntervalSeconds,
            syncIntervalSeconds = activeBoost.syncIntervalSeconds,
            source = PolicySource.ZONE_BOOST,
            activeScheduleId = null,
            activeZoneId = activeBoost.zoneId,
            manual = false,
            insideAllowedArea = insideAllowedArea,
            allowedAreaState = allowedAreaState,
            hasAllowedAreas = hasAllowedAreas,
            safetyCap = cap,
            overrideUntil = null,
        )
    }

    val activeSchedule = config.schedules
        .filter { it.enabled && it.isActiveAt(now, zone) }
        .sortedWith(
            compareByDescending<Schedule> { it.priority }
                .thenBy { it.locationIntervalSeconds }
                .thenBy { it.syncIntervalSeconds }
                .thenBy { it.id }
        )
        .firstOrNull()
    if (activeSchedule != null) {
        return PolicySelection(
            locationIntervalSeconds = activeSchedule.locationIntervalSeconds,
            syncIntervalSeconds = activeSchedule.syncIntervalSeconds,
            source = PolicySource.SCHEDULE,
            activeScheduleId = activeSchedule.id,
            activeZoneId = null,
            manual = false,
            insideAllowedArea = insideAllowedArea,
            allowedAreaState = allowedAreaState,
            hasAllowedAreas = hasAllowedAreas,
            safetyCap = cap,
            overrideUntil = null,
        )
    }

    val activeSteadyZone = zones
        .filter {
            it.steadyState.mode == "custom" &&
                zoneStates[it.id]?.state == ZoneGeofence.STATE_INSIDE
        }
        .sortedWith(
            compareByDescending<TrackerZone> { it.priority }
                .thenBy { it.steadyState.locationIntervalSeconds ?: Int.MAX_VALUE }
                .thenBy { it.steadyState.syncIntervalSeconds ?: Int.MAX_VALUE }
                .thenBy { it.id }
        )
        .firstOrNull()
    if (activeSteadyZone != null) {
        return PolicySelection(
            locationIntervalSeconds = activeSteadyZone.steadyState.locationIntervalSeconds
                ?: config.locationIntervalSeconds,
            syncIntervalSeconds = activeSteadyZone.steadyState.syncIntervalSeconds
                ?: config.syncIntervalSeconds,
            source = PolicySource.ZONE_STEADY,
            activeScheduleId = null,
            activeZoneId = activeSteadyZone.id,
            manual = false,
            insideAllowedArea = insideAllowedArea,
            allowedAreaState = allowedAreaState,
            hasAllowedAreas = hasAllowedAreas,
            safetyCap = cap,
            overrideUntil = null,
        )
    }

    return PolicySelection(
        locationIntervalSeconds = config.locationIntervalSeconds,
        syncIntervalSeconds = config.syncIntervalSeconds,
        source = PolicySource.BASE,
        activeScheduleId = null,
        activeZoneId = null,
        manual = false,
        insideAllowedArea = insideAllowedArea,
        allowedAreaState = allowedAreaState,
        hasAllowedAreas = hasAllowedAreas,
        safetyCap = cap,
        overrideUntil = null,
    )
}

data class EffectivePolicy(
    val locationIntervalSeconds: Int,
    val syncIntervalSeconds: Int,
    val source: PolicySource,
    val activeScheduleId: String?,
    val activeZoneId: String?,
    val manual: Boolean,
    val insideAllowedArea: Boolean,
    val safetyCapApplied: Boolean,
    val overrideUntil: Instant?,
    val nextChangeAt: Instant?,
    val nextChangeReason: String?,
    val allowedAreaState: AllowedAreaState = AllowedAreaState.UNKNOWN,
)

fun finalizePolicy(
    selection: PolicySelection,
    batteryPercent: Int,
    charging: Boolean,
    nextChange: Pair<Instant, String>? = null,
): EffectivePolicy {
    var location = selection.locationIntervalSeconds
    var sync = selection.syncIntervalSeconds
    var capApplied = false

    if (!selection.manual) {
        location = CyclePolicy.effectiveIntervalSeconds(location, batteryPercent, charging)
        sync = CyclePolicy.effectiveIntervalSeconds(sync, batteryPercent, charging)
        val cap = selection.safetyCap
        if (selection.hasAllowedAreas && !selection.insideAllowedArea && cap?.enabled == true) {
            if (location > cap.locationIntervalSeconds) {
                location = cap.locationIntervalSeconds
                capApplied = true
            }
            if (sync > cap.syncIntervalSeconds) {
                sync = cap.syncIntervalSeconds
                capApplied = true
            }
        }
    }

    return EffectivePolicy(
        locationIntervalSeconds = min(location, 86400),
        syncIntervalSeconds = min(sync, 86400),
        source = selection.source,
        activeScheduleId = selection.activeScheduleId,
        activeZoneId = selection.activeZoneId,
        manual = selection.manual,
        insideAllowedArea = selection.insideAllowedArea,
        allowedAreaState = selection.allowedAreaState,
        safetyCapApplied = capApplied,
        overrideUntil = selection.overrideUntil,
        nextChangeAt = nextChange?.first,
        nextChangeReason = nextChange?.second,
    )
}

fun nextPolicyChange(
    now: Instant,
    zone: ZoneId,
    config: TrackerConfig,
    boosts: List<ActiveBoost>,
): Pair<Instant, String>? {
    val candidates = mutableListOf<Pair<Instant, String>>()

    config.manualOverride?.let {
        if (it.overrideUntil.isAfter(now)) candidates.add(it.overrideUntil to "override_end")
    }
    boosts.filter { it.until.isAfter(now) }.forEach {
        candidates.add(it.until to "boost_end")
    }

    val local = now.atZone(zone)
    for (offset in -1..7) {
        val date = local.toLocalDate().plusDays(offset.toLong())
        for (schedule in config.schedules.filter { it.enabled }) {
            if (date.dayOfWeek.value !in schedule.days) continue
            val start = boundaryInstant(date, schedule.startMinute, zone)
            val endDate = if (schedule.endMinute <= schedule.startMinute) date.plusDays(1) else date
            val end = boundaryInstant(endDate, schedule.endMinute, zone)
            if (start.isAfter(now)) candidates.add(start to "schedule_start")
            if (end.isAfter(now)) candidates.add(end to "schedule_end")
        }
    }

    if (config.schedules.any { it.enabled }) {
        val midnight = local.toLocalDate().plusDays(1).atStartOfDay(zone).toInstant()
        if (midnight.isAfter(now)) candidates.add(midnight to "midnight")
    }

    return candidates.minWithOrNull(compareBy { it.first })
}

fun shouldRequestLocationAtLowBattery(policy: EffectivePolicy): Boolean =
    policy.manual || policy.safetyCapApplied

data class PolicyTransitionDecision(
    val forceLocation: Boolean,
    val forceUpload: Boolean,
)

object PolicyTransitionPlanner {
    fun decide(
        lastLocationIntervalSeconds: Int?,
        lastSyncIntervalSeconds: Int?,
        lastOverrideUntil: String?,
        policy: EffectivePolicy,
    ): PolicyTransitionDecision {
        var forceLocation = false
        var forceUpload = false
        if (lastLocationIntervalSeconds != null &&
            lastLocationIntervalSeconds > 0 &&
            policy.locationIntervalSeconds < lastLocationIntervalSeconds
        ) {
            forceLocation = true
            forceUpload = true
        }
        if (lastSyncIntervalSeconds != null &&
            lastSyncIntervalSeconds > 0 &&
            policy.syncIntervalSeconds < lastSyncIntervalSeconds
        ) {
            forceUpload = true
        }
        val overrideUntil = policy.overrideUntil?.toString()?.takeIf { it.isNotBlank() }
        if (lastOverrideUntil.isNullOrBlank() && overrideUntil != null) {
            forceLocation = true
            forceUpload = true
        }
        return PolicyTransitionDecision(forceLocation, forceUpload)
    }
}
