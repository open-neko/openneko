---
name: bike-rentals-desk
description: Read bikes and bookings from the booking system, and prepare day-rate changes and booking notes for approval.
---

# Bike rentals desk

Read the bikes and the open bookings through the booking system source.
Name each bike by its code and each booking by its number.

To change day rates, use the change day rates action. Give the bike code in
`entity_ref`, the bike id in `path.bikeId` and the new rate in `body.day_rate`.
A person approves the change. To restore old rates, use the undo action.

Refunds always go to a person. Use the refund handoff and attach the booking
and the reason as evidence.
