package org.kidstracker.client

import java.time.Instant
import java.time.ZoneId

enum class PolicySource(val wire: String) {
    MANUAL("manual"),
    ZONE_BOOST("zone_boost"),
    SCHEDULE("schedule"),
    ZONE_STEADY("zone_steady"),
    BASE("base"),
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
)

fun Schedule.isActiveAt(now: Instant, zone: ZoneId): Boolean {
    val local = now.atZone(zone)
    for (offset in 0..1) {
        val date = local.toLocalDate().minusDays(offset.toLong())
        if (date.dayOfWeek.value !in days) continue
        val start = date.atTime(startMinute / 60, startMinute % 60).atZone(zone).toInstant()
        val endDate = if (endMinute <= startMinute) date.plusDays(1) else date
        val end = endDate.atTime(endMinute / 60, endMinute % 60).atZone(zone).toInstant()
        if (!now.isBefore(start) && now.isBefore(end)) return true
    }
    return false
}

fun selectPolicy(
    now: Instant,
    zone: ZoneId,
    config: TrackerConfig,
    zones: List<TrackerZone>,
    zoneStates: Map<String, ZoneState>,
    boosts: List<ActiveBoost>,
): PolicySelection {
    val allowedZones = zones.filter { it.allowedArea }
    val hasAllowedAreas = allowedZones.isNotEmpty()
    val insideAllowedArea = allowedZones.any { zoneStates[it.id]?.state == ZoneGeofence.STATE_INSIDE }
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
            hasAllowedAreas = hasAllowedAreas,
            safetyCap = cap,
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
            hasAllowedAreas = hasAllowedAreas,
            safetyCap = cap,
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
            hasAllowedAreas = hasAllowedAreas,
            safetyCap = cap,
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
            hasAllowedAreas = hasAllowedAreas,
            safetyCap = cap,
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
        hasAllowedAreas = hasAllowedAreas,
        safetyCap = cap,
    )
}
