# Administrator alerts

Sign in as the panel owner and open **Settings → Alerts**.

- **Alert settings** controls the sender, recipients and which categories send email. Use **Save alerts** to apply edits. **Send test email** uses the addresses in the form without saving your changes.
- **View alerts** lists the newest entries first. Open this tab to load current history, or use **Refresh**. Changing tabs preserves unsaved settings.

LiteCP records alerts even when email or an individual category is off. Turning email back on does not queue past sign-ins. An ongoing problem may still qualify for a notification when delivery is enabled again.

## Reading the history

Each entry shows the issue, severity, time, details and email status. **Open section** takes you to the relevant panel area. Monitored issues show **Active**, **Acknowledged** or **Resolved**. One-time events such as sign-ins do not have a resolution state. Repeated observations of an ongoing issue share one incident. A recurrence after resolution opens a new incident.

**Email sent** means the local mail service accepted the message. Check the recipient's inbox to confirm delivery. **Email failed** means submission failed. **Email pending** indicates an incident eligible for a future submission. **Email disabled** and **Category disabled** explain why email was off. **Not sent** means there is no recorded submission or pending delivery. Further reminders and retry attempts appear separately. A single email can cover multiple alerts.

LiteCP keeps the latest 10,000 history entries. On upgrade, it uses retained Operations records and their last known email attempts. Older attempts and previously unrecorded sign-ins cannot be reconstructed.

## Deleting entries

Search by issue, severity, status or detail, or filter by **Email status**. Use **Delete** for one entry, or select entries across pages and choose **Delete selected**. **Select all** includes every matching page. Changing a filter clears the selection.

Review the confirmation before deleting. If any selected entry has already disappeared, refresh and select again. Deletion clears history only. It leaves live monitoring, acknowledgements, queued notifications and the activity log intact. A new notification for the same problem can appear later.
