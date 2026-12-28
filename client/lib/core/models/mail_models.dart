import 'package:flutter/foundation.dart';

@immutable
class ProviderPreset {
  const ProviderPreset({
    required this.id,
    required this.name,
    required this.imapHost,
    required this.imapPort,
    required this.imapSecurity,
    required this.smtpHost,
    required this.smtpPort,
    required this.smtpSecurity,
    required this.serverSavesSent,
    required this.defaultColor,
    required this.hint,
  });

  final String id;
  final String name;
  final String imapHost;
  final int imapPort;
  final String imapSecurity; // 'tls' | 'starttls'
  final String smtpHost;
  final int smtpPort;
  final String smtpSecurity; // 'tls' | 'starttls'
  final bool serverSavesSent;
  final String defaultColor;
  final String hint;

  factory ProviderPreset.fromJson(Map<String, dynamic> json) {
    return ProviderPreset(
      id: json['id'] as String? ?? '',
      name: json['name'] as String? ?? '',
      imapHost: json['imap_host'] as String? ?? '',
      imapPort: (json['imap_port'] as num?)?.toInt() ?? 993,
      imapSecurity: json['imap_security'] as String? ?? 'tls',
      smtpHost: json['smtp_host'] as String? ?? '',
      smtpPort: (json['smtp_port'] as num?)?.toInt() ?? 465,
      smtpSecurity: json['smtp_security'] as String? ?? 'tls',
      serverSavesSent: json['server_saves_sent'] as bool? ?? true,
      defaultColor: json['default_color'] as String? ?? '#3b82f6',
      hint: json['hint'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'name': name,
        'imap_host': imapHost,
        'imap_port': imapPort,
        'imap_security': imapSecurity,
        'smtp_host': smtpHost,
        'smtp_port': smtpPort,
        'smtp_security': smtpSecurity,
        'server_saves_sent': serverSavesSent,
        'default_color': defaultColor,
        'hint': hint,
      };

  ProviderPreset copyWith({
    String? id,
    String? name,
    String? imapHost,
    int? imapPort,
    String? imapSecurity,
    String? smtpHost,
    int? smtpPort,
    String? smtpSecurity,
    bool? serverSavesSent,
    String? defaultColor,
    String? hint,
  }) =>
      ProviderPreset(
        id: id ?? this.id,
        name: name ?? this.name,
        imapHost: imapHost ?? this.imapHost,
        imapPort: imapPort ?? this.imapPort,
        imapSecurity: imapSecurity ?? this.imapSecurity,
        smtpHost: smtpHost ?? this.smtpHost,
        smtpPort: smtpPort ?? this.smtpPort,
        smtpSecurity: smtpSecurity ?? this.smtpSecurity,
        serverSavesSent: serverSavesSent ?? this.serverSavesSent,
        defaultColor: defaultColor ?? this.defaultColor,
        hint: hint ?? this.hint,
      );
}

@immutable
class MailOAuthProviderInfo {
  const MailOAuthProviderInfo({
    required this.id,
    required this.name,
    required this.enabled,
  });

  final String id;
  final String name;
  final bool enabled;

  factory MailOAuthProviderInfo.fromJson(Map<String, dynamic> json) =>
      MailOAuthProviderInfo(
        id: json['id'] as String? ?? '',
        name: json['name'] as String? ?? '',
        enabled: json['enabled'] as bool? ?? false,
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'name': name,
        'enabled': enabled,
      };

  MailOAuthProviderInfo copyWith({String? id, String? name, bool? enabled}) =>
      MailOAuthProviderInfo(
        id: id ?? this.id,
        name: name ?? this.name,
        enabled: enabled ?? this.enabled,
      );
}

@immutable
class MailAccount {
  const MailAccount({
    required this.id,
    required this.userId,
    required this.email,
    required this.displayName,
    required this.providerPreset,
    required this.authType,
    required this.imapHost,
    required this.imapPort,
    required this.imapSecurity,
    required this.smtpHost,
    required this.smtpPort,
    required this.smtpSecurity,
    required this.username,
    required this.serverSavesSent,
    required this.colorHex,
    required this.syncStatus,
    this.lastError,
    this.lastSyncAt,
    this.signatureHtml,
    this.signatureText,
    this.sendAsAliases,
    this.undoSendSeconds,
    this.isManaged,
    this.managedMailbox,
    required this.createdAt,
  });

  final String id;
  final String userId;
  final String email;
  final String displayName;
  final String providerPreset;
  final String authType;
  final String imapHost;
  final int imapPort;
  final String imapSecurity;
  final String smtpHost;
  final int smtpPort;
  final String smtpSecurity;
  final String username;
  final bool serverSavesSent;
  final String colorHex;
  final String syncStatus; // idle | syncing | error | auth_required | paused
  final String? lastError;
  final String? lastSyncAt;
  final String? signatureHtml;
  final String? signatureText;
  final List<String>? sendAsAliases;
  final int? undoSendSeconds;
  final bool? isManaged;
  final Map<String, dynamic>? managedMailbox;
  final String createdAt;

  factory MailAccount.fromJson(Map<String, dynamic> json) {
    return MailAccount(
      id: json['id'] as String? ?? '',
      userId: json['user_id'] as String? ?? '',
      email: json['email'] as String? ?? '',
      displayName: json['display_name'] as String? ?? '',
      providerPreset: json['provider_preset'] as String? ?? '',
      authType: json['auth_type'] as String? ?? 'password',
      imapHost: json['imap_host'] as String? ?? '',
      imapPort: (json['imap_port'] as num?)?.toInt() ?? 993,
      imapSecurity: json['imap_security'] as String? ?? 'tls',
      smtpHost: json['smtp_host'] as String? ?? '',
      smtpPort: (json['smtp_port'] as num?)?.toInt() ?? 465,
      smtpSecurity: json['smtp_security'] as String? ?? 'tls',
      username: json['username'] as String? ?? '',
      serverSavesSent: json['server_saves_sent'] as bool? ?? true,
      colorHex: json['color_hex'] as String? ?? '#3b82f6',
      syncStatus: json['sync_status'] as String? ?? 'idle',
      lastError: json['last_error'] as String?,
      lastSyncAt: json['last_sync_at'] as String?,
      signatureHtml: json['signature_html'] as String?,
      signatureText: json['signature_text'] as String?,
      sendAsAliases: (json['send_as_aliases'] as List<dynamic>?)
          ?.map((e) => e.toString())
          .toList(growable: false),
      undoSendSeconds: (json['undo_send_seconds'] as num?)?.toInt(),
      isManaged: json['is_managed'] as bool?,
      managedMailbox: json['managed_mailbox'] is Map<String, dynamic>
          ? Map<String, dynamic>.from(
              json['managed_mailbox'] as Map<String, dynamic>,
            )
          : null,
      createdAt: json['created_at'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'user_id': userId,
        'email': email,
        'display_name': displayName,
        'provider_preset': providerPreset,
        'auth_type': authType,
        'imap_host': imapHost,
        'imap_port': imapPort,
        'imap_security': imapSecurity,
        'smtp_host': smtpHost,
        'smtp_port': smtpPort,
        'smtp_security': smtpSecurity,
        'username': username,
        'server_saves_sent': serverSavesSent,
        'color_hex': colorHex,
        'sync_status': syncStatus,
        if (lastError != null) 'last_error': lastError,
        if (lastSyncAt != null) 'last_sync_at': lastSyncAt,
        if (signatureHtml != null) 'signature_html': signatureHtml,
        if (signatureText != null) 'signature_text': signatureText,
        if (sendAsAliases != null) 'send_as_aliases': sendAsAliases,
        if (undoSendSeconds != null) 'undo_send_seconds': undoSendSeconds,
        if (isManaged != null) 'is_managed': isManaged,
        if (managedMailbox != null) 'managed_mailbox': managedMailbox,
        'created_at': createdAt,
      };

  MailAccount copyWith({
    String? id,
    String? userId,
    String? email,
    String? displayName,
    String? providerPreset,
    String? authType,
    String? imapHost,
    int? imapPort,
    String? imapSecurity,
    String? smtpHost,
    int? smtpPort,
    String? smtpSecurity,
    String? username,
    bool? serverSavesSent,
    String? colorHex,
    String? syncStatus,
    String? lastError,
    String? lastSyncAt,
    String? signatureHtml,
    String? signatureText,
    List<String>? sendAsAliases,
    int? undoSendSeconds,
    bool? isManaged,
    Map<String, dynamic>? managedMailbox,
    String? createdAt,
  }) =>
      MailAccount(
        id: id ?? this.id,
        userId: userId ?? this.userId,
        email: email ?? this.email,
        displayName: displayName ?? this.displayName,
        providerPreset: providerPreset ?? this.providerPreset,
        authType: authType ?? this.authType,
        imapHost: imapHost ?? this.imapHost,
        imapPort: imapPort ?? this.imapPort,
        imapSecurity: imapSecurity ?? this.imapSecurity,
        smtpHost: smtpHost ?? this.smtpHost,
        smtpPort: smtpPort ?? this.smtpPort,
        smtpSecurity: smtpSecurity ?? this.smtpSecurity,
        username: username ?? this.username,
        serverSavesSent: serverSavesSent ?? this.serverSavesSent,
        colorHex: colorHex ?? this.colorHex,
        syncStatus: syncStatus ?? this.syncStatus,
        lastError: lastError ?? this.lastError,
        lastSyncAt: lastSyncAt ?? this.lastSyncAt,
        signatureHtml: signatureHtml ?? this.signatureHtml,
        signatureText: signatureText ?? this.signatureText,
        sendAsAliases: sendAsAliases ?? this.sendAsAliases,
        undoSendSeconds: undoSendSeconds ?? this.undoSendSeconds,
        isManaged: isManaged ?? this.isManaged,
        managedMailbox: managedMailbox ?? this.managedMailbox,
        createdAt: createdAt ?? this.createdAt,
      );
}

@immutable
class Address {
  const Address({
    required this.name,
    required this.email,
  });

  final String name;
  final String email;

  factory Address.fromJson(Map<String, dynamic> json) => Address(
        name: json['name'] as String? ?? '',
        email: json['email'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'name': name,
        'email': email,
      };

  Address copyWith({String? name, String? email}) =>
      Address(name: name ?? this.name, email: email ?? this.email);

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is Address && name == other.name && email == other.email;

  @override
  int get hashCode => Object.hash(name, email);
}

@immutable
class Label {
  const Label({
    required this.id,
    required this.name,
    required this.colorHex,
    this.imapKeyword,
  });

  final String id;
  final String name;
  final String colorHex;
  final String? imapKeyword;

  factory Label.fromJson(Map<String, dynamic> json) => Label(
        id: json['id'] as String? ?? '',
        name: json['name'] as String? ?? '',
        colorHex: json['color_hex'] as String? ?? '#3b82f6',
        imapKeyword: json['imap_keyword'] as String?,
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'name': name,
        'color_hex': colorHex,
        if (imapKeyword != null) 'imap_keyword': imapKeyword,
      };

  Label copyWith({
    String? id,
    String? name,
    String? colorHex,
    String? imapKeyword,
  }) =>
      Label(
        id: id ?? this.id,
        name: name ?? this.name,
        colorHex: colorHex ?? this.colorHex,
        imapKeyword: imapKeyword ?? this.imapKeyword,
      );
}

@immutable
class ThreadSummary {
  const ThreadSummary({
    this.otpCode,
    required this.id,
    required this.accountId,
    required this.accountEmail,
    required this.accountName,
    required this.accountColor,
    required this.subject,
    required this.snippet,
    required this.participants,
    required this.primarySender,
    required this.messageCount,
    required this.unreadCount,
    required this.isStarred,
    required this.hasAttachments,
    required this.primaryRole,
    this.aiCategory,
    this.snoozedUntil,
    this.followupAt,
    this.followupTriggered,
    this.screenerStatus,
    this.labels = const [],
    required this.lastMessageAt,
  });

  final String? otpCode;
  final String id;
  final String accountId;
  final String accountEmail;
  final String accountName;
  final String accountColor;
  final String subject;
  final String snippet;
  final List<Address> participants;
  final String primarySender;
  final int messageCount;
  final int unreadCount;
  final bool isStarred;
  final bool hasAttachments;
  final String primaryRole;
  final String? aiCategory;
  final String? snoozedUntil;
  final String? followupAt;
  final bool? followupTriggered;
  final String? screenerStatus; // approved | pending | blocked
  final List<Label> labels;
  final String lastMessageAt;

  bool get isUnread => unreadCount > 0;

  factory ThreadSummary.fromJson(Map<String, dynamic> json) {
    return ThreadSummary(
      otpCode: json['otp_code'] as String?,
      id: json['id'] as String? ?? '',
      accountId: json['account_id'] as String? ?? '',
      accountEmail: json['account_email'] as String? ?? '',
      accountName: json['account_name'] as String? ?? '',
      accountColor: json['account_color'] as String? ?? '#3b82f6',
      subject: json['subject'] as String? ?? '',
      snippet: json['snippet'] as String? ?? '',
      participants: (json['participants'] as List<dynamic>?)
              ?.whereType<Map<String, dynamic>>()
              .map(Address.fromJson)
              .toList(growable: false) ??
          const [],
      primarySender: json['primary_sender'] as String? ?? '',
      messageCount: (json['message_count'] as num?)?.toInt() ?? 0,
      unreadCount: (json['unread_count'] as num?)?.toInt() ?? 0,
      isStarred: json['is_starred'] as bool? ?? false,
      hasAttachments: json['has_attachments'] as bool? ?? false,
      primaryRole: json['primary_role'] as String? ?? 'inbox',
      aiCategory: json['ai_category'] as String?,
      snoozedUntil: json['snoozed_until'] as String?,
      followupAt: json['followup_at'] as String?,
      followupTriggered: json['followup_triggered'] as bool?,
      screenerStatus: json['screener_status'] as String?,
      labels: (json['labels'] as List<dynamic>?)
              ?.whereType<Map<String, dynamic>>()
              .map(Label.fromJson)
              .toList(growable: false) ??
          const [],
      lastMessageAt: json['last_message_at'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() => {
        if (otpCode != null) 'otp_code': otpCode,
        'id': id,
        'account_id': accountId,
        'account_email': accountEmail,
        'account_name': accountName,
        'account_color': accountColor,
        'subject': subject,
        'snippet': snippet,
        'participants':
            participants.map((e) => e.toJson()).toList(growable: false),
        'primary_sender': primarySender,
        'message_count': messageCount,
        'unread_count': unreadCount,
        'is_starred': isStarred,
        'has_attachments': hasAttachments,
        'primary_role': primaryRole,
        if (aiCategory != null) 'ai_category': aiCategory,
        if (snoozedUntil != null) 'snoozed_until': snoozedUntil,
        if (followupAt != null) 'followup_at': followupAt,
        if (followupTriggered != null) 'followup_triggered': followupTriggered,
        if (screenerStatus != null) 'screener_status': screenerStatus,
        'labels': labels.map((e) => e.toJson()).toList(growable: false),
        'last_message_at': lastMessageAt,
      };

  ThreadSummary copyWith({
    String? otpCode,
    String? id,
    String? accountId,
    String? accountEmail,
    String? accountName,
    String? accountColor,
    String? subject,
    String? snippet,
    List<Address>? participants,
    String? primarySender,
    int? messageCount,
    int? unreadCount,
    bool? isStarred,
    bool? hasAttachments,
    String? primaryRole,
    String? aiCategory,
    String? snoozedUntil,
    bool clearSnoozedUntil = false,
    String? followupAt,
    bool clearFollowupAt = false,
    bool? followupTriggered,
    String? screenerStatus,
    List<Label>? labels,
    String? lastMessageAt,
  }) =>
      ThreadSummary(
        otpCode: otpCode ?? this.otpCode,
        id: id ?? this.id,
        accountId: accountId ?? this.accountId,
        accountEmail: accountEmail ?? this.accountEmail,
        accountName: accountName ?? this.accountName,
        accountColor: accountColor ?? this.accountColor,
        subject: subject ?? this.subject,
        snippet: snippet ?? this.snippet,
        participants: participants ?? this.participants,
        primarySender: primarySender ?? this.primarySender,
        messageCount: messageCount ?? this.messageCount,
        unreadCount: unreadCount ?? this.unreadCount,
        isStarred: isStarred ?? this.isStarred,
        hasAttachments: hasAttachments ?? this.hasAttachments,
        primaryRole: primaryRole ?? this.primaryRole,
        aiCategory: aiCategory ?? this.aiCategory,
        snoozedUntil:
            clearSnoozedUntil ? null : (snoozedUntil ?? this.snoozedUntil),
        followupAt: clearFollowupAt ? null : (followupAt ?? this.followupAt),
        followupTriggered: followupTriggered ?? this.followupTriggered,
        screenerStatus: screenerStatus ?? this.screenerStatus,
        labels: labels ?? this.labels,
        lastMessageAt: lastMessageAt ?? this.lastMessageAt,
      );
}

@immutable
class AttachmentMeta {
  const AttachmentMeta({
    required this.id,
    required this.messageId,
    required this.filename,
    required this.contentType,
    required this.sizeBytes,
    this.contentId,
    required this.isInline,
    this.storedRemotely,
  });

  final String id;
  final String messageId;
  final String filename;
  final String contentType;
  final int sizeBytes;
  final String? contentId;
  final bool isInline;
  final bool? storedRemotely;

  factory AttachmentMeta.fromJson(Map<String, dynamic> json) => AttachmentMeta(
        id: json['id'] as String? ?? '',
        messageId: json['message_id'] as String? ?? '',
        filename: json['filename'] as String? ?? '',
        contentType: json['content_type'] as String? ?? '',
        sizeBytes: (json['size_bytes'] as num?)?.toInt() ?? 0,
        contentId: json['content_id'] as String?,
        isInline: json['is_inline'] as bool? ?? false,
        storedRemotely: json['stored_remotely'] as bool?,
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'message_id': messageId,
        'filename': filename,
        'content_type': contentType,
        'size_bytes': sizeBytes,
        if (contentId != null) 'content_id': contentId,
        'is_inline': isInline,
        if (storedRemotely != null) 'stored_remotely': storedRemotely,
      };

  AttachmentMeta copyWith({
    String? id,
    String? messageId,
    String? filename,
    String? contentType,
    int? sizeBytes,
    String? contentId,
    bool? isInline,
    bool? storedRemotely,
  }) =>
      AttachmentMeta(
        id: id ?? this.id,
        messageId: messageId ?? this.messageId,
        filename: filename ?? this.filename,
        contentType: contentType ?? this.contentType,
        sizeBytes: sizeBytes ?? this.sizeBytes,
        contentId: contentId ?? this.contentId,
        isInline: isInline ?? this.isInline,
        storedRemotely: storedRemotely ?? this.storedRemotely,
      );
}

@immutable
class UploadedBlob {
  const UploadedBlob({
    required this.id,
    required this.filename,
    required this.contentType,
    required this.sizeBytes,
  });

  final String id;
  final String filename;
  final String contentType;
  final int sizeBytes;

  factory UploadedBlob.fromJson(Map<String, dynamic> json) => UploadedBlob(
        id: json['id'] as String? ?? '',
        filename: json['filename'] as String? ?? '',
        contentType: json['content_type'] as String? ?? '',
        sizeBytes: (json['size_bytes'] as num?)?.toInt() ?? 0,
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'filename': filename,
        'content_type': contentType,
        'size_bytes': sizeBytes,
      };

  UploadedBlob copyWith({
    String? id,
    String? filename,
    String? contentType,
    int? sizeBytes,
  }) =>
      UploadedBlob(
        id: id ?? this.id,
        filename: filename ?? this.filename,
        contentType: contentType ?? this.contentType,
        sizeBytes: sizeBytes ?? this.sizeBytes,
      );
}

@immutable
class MessageAuthResults {
  const MessageAuthResults({
    this.spf,
    this.dkim,
    this.dmarc,
    this.raw,
  });

  final String? spf;
  final String? dkim;
  final String? dmarc;
  final String? raw;

  factory MessageAuthResults.fromJson(Map<String, dynamic> json) =>
      MessageAuthResults(
        spf: json['spf'] as String?,
        dkim: json['dkim'] as String?,
        dmarc: json['dmarc'] as String?,
        raw: json['raw'] as String?,
      );

  Map<String, dynamic> toJson() => {
        if (spf != null) 'spf': spf,
        if (dkim != null) 'dkim': dkim,
        if (dmarc != null) 'dmarc': dmarc,
        if (raw != null) 'raw': raw,
      };

  MessageAuthResults copyWith({
    String? spf,
    String? dkim,
    String? dmarc,
    String? raw,
  }) =>
      MessageAuthResults(
        spf: spf ?? this.spf,
        dkim: dkim ?? this.dkim,
        dmarc: dmarc ?? this.dmarc,
        raw: raw ?? this.raw,
      );
}

@immutable
class CalendarAttendee {
  const CalendarAttendee({
    this.name,
    required this.email,
    this.status,
    this.role,
  });

  final String? name;
  final String email;
  final String? status;
  final String? role;

  factory CalendarAttendee.fromJson(Map<String, dynamic> json) =>
      CalendarAttendee(
        name: json['name'] as String?,
        email: json['email'] as String? ?? '',
        status: json['status'] as String?,
        role: json['role'] as String?,
      );

  Map<String, dynamic> toJson() => {
        if (name != null) 'name': name,
        'email': email,
        if (status != null) 'status': status,
        if (role != null) 'role': role,
      };

  CalendarAttendee copyWith({
    String? name,
    String? email,
    String? status,
    String? role,
  }) =>
      CalendarAttendee(
        name: name ?? this.name,
        email: email ?? this.email,
        status: status ?? this.status,
        role: role ?? this.role,
      );
}

@immutable
class CalendarEventMeta {
  const CalendarEventMeta({
    required this.uid,
    this.method,
    required this.summary,
    this.description,
    this.location,
    this.startAt,
    this.endAt,
    this.allDay,
    this.organizer,
    this.organizerCn,
    this.attendees,
    this.status,
    this.sequence,
    this.rawIcs,
  });

  final String uid;
  final String? method;
  final String summary;
  final String? description;
  final String? location;
  final String? startAt;
  final String? endAt;
  final bool? allDay;
  final String? organizer;
  final String? organizerCn;
  final List<CalendarAttendee>? attendees;
  final String? status;
  final int? sequence;
  final String? rawIcs;

  factory CalendarEventMeta.fromJson(Map<String, dynamic> json) =>
      CalendarEventMeta(
        uid: json['uid'] as String? ?? '',
        method: json['method'] as String?,
        summary: json['summary'] as String? ?? '',
        description: json['description'] as String?,
        location: json['location'] as String?,
        startAt: json['start_at'] as String?,
        endAt: json['end_at'] as String?,
        allDay: json['all_day'] as bool?,
        organizer: json['organizer'] as String?,
        organizerCn: json['organizer_cn'] as String?,
        attendees: (json['attendees'] as List<dynamic>?)
            ?.whereType<Map<String, dynamic>>()
            .map(CalendarAttendee.fromJson)
            .toList(growable: false),
        status: json['status'] as String?,
        sequence: (json['sequence'] as num?)?.toInt(),
        rawIcs: json['raw_ics'] as String?,
      );

  Map<String, dynamic> toJson() => {
        'uid': uid,
        if (method != null) 'method': method,
        'summary': summary,
        if (description != null) 'description': description,
        if (location != null) 'location': location,
        if (startAt != null) 'start_at': startAt,
        if (endAt != null) 'end_at': endAt,
        if (allDay != null) 'all_day': allDay,
        if (organizer != null) 'organizer': organizer,
        if (organizerCn != null) 'organizer_cn': organizerCn,
        if (attendees != null)
          'attendees': attendees!.map((e) => e.toJson()).toList(growable: false),
        if (status != null) 'status': status,
        if (sequence != null) 'sequence': sequence,
        if (rawIcs != null) 'raw_ics': rawIcs,
      };

  CalendarEventMeta copyWith({
    String? uid,
    String? method,
    String? summary,
    String? description,
    String? location,
    String? startAt,
    String? endAt,
    bool? allDay,
    String? organizer,
    String? organizerCn,
    List<CalendarAttendee>? attendees,
    String? status,
    int? sequence,
    String? rawIcs,
  }) =>
      CalendarEventMeta(
        uid: uid ?? this.uid,
        method: method ?? this.method,
        summary: summary ?? this.summary,
        description: description ?? this.description,
        location: location ?? this.location,
        startAt: startAt ?? this.startAt,
        endAt: endAt ?? this.endAt,
        allDay: allDay ?? this.allDay,
        organizer: organizer ?? this.organizer,
        organizerCn: organizerCn ?? this.organizerCn,
        attendees: attendees ?? this.attendees,
        status: status ?? this.status,
        sequence: sequence ?? this.sequence,
        rawIcs: rawIcs ?? this.rawIcs,
      );
}

@immutable
class MessageDetail {
  const MessageDetail({
    required this.id,
    required this.accountId,
    required this.threadId,
    required this.folderId,
    required this.rfcMessageId,
    required this.inReplyTo,
    required this.references,
    required this.fromName,
    required this.fromEmail,
    this.fromAlias,
    required this.to,
    required this.cc,
    this.replyTo,
    required this.subject,
    required this.bodyText,
    required this.bodyHtml,
    required this.isRead,
    required this.isStarred,
    this.isDraft,
    this.isAiPredraft,
    this.sendStatus,
    this.sendError,
    required this.sentAt,
    this.listUnsubscribeUrl,
    this.listUnsubscribePost,
    this.authResults,
    this.calendarEvent,
    this.attachments = const [],
  });

  final String id;
  final String accountId;
  final String threadId;
  final String folderId;
  final String rfcMessageId;
  final String inReplyTo;
  final List<String> references;
  final String fromName;
  final String fromEmail;
  final String? fromAlias;
  final List<Address> to;
  final List<Address> cc;
  final List<Address>? replyTo;
  final String subject;
  final String bodyText;
  final String bodyHtml;
  final bool isRead;
  final bool isStarred;
  final bool? isDraft;
  final bool? isAiPredraft;
  final String? sendStatus;
  final String? sendError;
  final String sentAt;
  final String? listUnsubscribeUrl;
  final bool? listUnsubscribePost;
  final MessageAuthResults? authResults;
  final CalendarEventMeta? calendarEvent;
  final List<AttachmentMeta> attachments;

  factory MessageDetail.fromJson(Map<String, dynamic> json) => MessageDetail(
        id: json['id'] as String? ?? '',
        accountId: json['account_id'] as String? ?? '',
        threadId: json['thread_id'] as String? ?? '',
        folderId: json['folder_id'] as String? ?? '',
        rfcMessageId: json['rfc_message_id'] as String? ?? '',
        inReplyTo: json['in_reply_to'] as String? ?? '',
        references: (json['references'] as List<dynamic>?)
                ?.map((e) => e.toString())
                .toList(growable: false) ??
            const [],
        fromName: json['from_name'] as String? ?? '',
        fromEmail: json['from_email'] as String? ?? '',
        fromAlias: json['from_alias'] as String?,
        to: (json['to'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(Address.fromJson)
                .toList(growable: false) ??
            const [],
        cc: (json['cc'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(Address.fromJson)
                .toList(growable: false) ??
            const [],
        replyTo: (json['reply_to'] as List<dynamic>?)
            ?.whereType<Map<String, dynamic>>()
            .map(Address.fromJson)
            .toList(growable: false),
        subject: json['subject'] as String? ?? '',
        bodyText: json['body_text'] as String? ?? '',
        bodyHtml: json['body_html'] as String? ?? '',
        isRead: json['is_read'] as bool? ?? false,
        isStarred: json['is_starred'] as bool? ?? false,
        isDraft: json['is_draft'] as bool?,
        isAiPredraft: json['is_ai_predraft'] as bool?,
        sendStatus: json['send_status'] as String?,
        sendError: json['send_error'] as String?,
        sentAt: json['sent_at'] as String? ?? '',
        listUnsubscribeUrl: json['list_unsubscribe_url'] as String?,
        listUnsubscribePost: json['list_unsubscribe_post'] as bool?,
        authResults: json['auth_results'] is Map<String, dynamic>
            ? MessageAuthResults.fromJson(
                json['auth_results'] as Map<String, dynamic>,
              )
            : null,
        calendarEvent: json['calendar_event'] is Map<String, dynamic>
            ? CalendarEventMeta.fromJson(
                json['calendar_event'] as Map<String, dynamic>,
              )
            : null,
        attachments: (json['attachments'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(AttachmentMeta.fromJson)
                .toList(growable: false) ??
            const [],
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'account_id': accountId,
        'thread_id': threadId,
        'folder_id': folderId,
        'rfc_message_id': rfcMessageId,
        'in_reply_to': inReplyTo,
        'references': references,
        'from_name': fromName,
        'from_email': fromEmail,
        if (fromAlias != null) 'from_alias': fromAlias,
        'to': to.map((e) => e.toJson()).toList(growable: false),
        'cc': cc.map((e) => e.toJson()).toList(growable: false),
        if (replyTo != null)
          'reply_to': replyTo!.map((e) => e.toJson()).toList(growable: false),
        'subject': subject,
        'body_text': bodyText,
        'body_html': bodyHtml,
        'is_read': isRead,
        'is_starred': isStarred,
        if (isDraft != null) 'is_draft': isDraft,
        if (isAiPredraft != null) 'is_ai_predraft': isAiPredraft,
        if (sendStatus != null) 'send_status': sendStatus,
        if (sendError != null) 'send_error': sendError,
        'sent_at': sentAt,
        if (listUnsubscribeUrl != null)
          'list_unsubscribe_url': listUnsubscribeUrl,
        if (listUnsubscribePost != null)
          'list_unsubscribe_post': listUnsubscribePost,
        if (authResults != null) 'auth_results': authResults!.toJson(),
        if (calendarEvent != null) 'calendar_event': calendarEvent!.toJson(),
        'attachments':
            attachments.map((e) => e.toJson()).toList(growable: false),
      };

  MessageDetail copyWith({
    String? id,
    String? accountId,
    String? threadId,
    String? folderId,
    String? rfcMessageId,
    String? inReplyTo,
    List<String>? references,
    String? fromName,
    String? fromEmail,
    String? fromAlias,
    List<Address>? to,
    List<Address>? cc,
    List<Address>? replyTo,
    String? subject,
    String? bodyText,
    String? bodyHtml,
    bool? isRead,
    bool? isStarred,
    bool? isDraft,
    bool? isAiPredraft,
    String? sendStatus,
    String? sendError,
    String? sentAt,
    String? listUnsubscribeUrl,
    bool? listUnsubscribePost,
    MessageAuthResults? authResults,
    CalendarEventMeta? calendarEvent,
    List<AttachmentMeta>? attachments,
  }) =>
      MessageDetail(
        id: id ?? this.id,
        accountId: accountId ?? this.accountId,
        threadId: threadId ?? this.threadId,
        folderId: folderId ?? this.folderId,
        rfcMessageId: rfcMessageId ?? this.rfcMessageId,
        inReplyTo: inReplyTo ?? this.inReplyTo,
        references: references ?? this.references,
        fromName: fromName ?? this.fromName,
        fromEmail: fromEmail ?? this.fromEmail,
        fromAlias: fromAlias ?? this.fromAlias,
        to: to ?? this.to,
        cc: cc ?? this.cc,
        replyTo: replyTo ?? this.replyTo,
        subject: subject ?? this.subject,
        bodyText: bodyText ?? this.bodyText,
        bodyHtml: bodyHtml ?? this.bodyHtml,
        isRead: isRead ?? this.isRead,
        isStarred: isStarred ?? this.isStarred,
        isDraft: isDraft ?? this.isDraft,
        isAiPredraft: isAiPredraft ?? this.isAiPredraft,
        sendStatus: sendStatus ?? this.sendStatus,
        sendError: sendError ?? this.sendError,
        sentAt: sentAt ?? this.sentAt,
        listUnsubscribeUrl: listUnsubscribeUrl ?? this.listUnsubscribeUrl,
        listUnsubscribePost: listUnsubscribePost ?? this.listUnsubscribePost,
        authResults: authResults ?? this.authResults,
        calendarEvent: calendarEvent ?? this.calendarEvent,
        attachments: attachments ?? this.attachments,
      );
}

@immutable
class ThreadDetail {
  const ThreadDetail({
    required this.thread,
    required this.messages,
    this.drafts = const [],
  });

  final ThreadSummary thread;
  final List<MessageDetail> messages;
  final List<Draft> drafts;

  factory ThreadDetail.fromJson(Map<String, dynamic> json) => ThreadDetail(
        thread: ThreadSummary.fromJson(
          json['thread'] as Map<String, dynamic>? ?? const {},
        ),
        messages: (json['messages'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(MessageDetail.fromJson)
                .toList(growable: false) ??
            const [],
        drafts: (json['drafts'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(Draft.fromJson)
                .toList(growable: false) ??
            const [],
      );

  Map<String, dynamic> toJson() => {
        'thread': thread.toJson(),
        'messages': messages.map((e) => e.toJson()).toList(growable: false),
        'drafts': drafts.map((e) => e.toJson()).toList(growable: false),
      };

  ThreadDetail copyWith({
    ThreadSummary? thread,
    List<MessageDetail>? messages,
    List<Draft>? drafts,
  }) =>
      ThreadDetail(
        thread: thread ?? this.thread,
        messages: messages ?? this.messages,
        drafts: drafts ?? this.drafts,
      );
}

@immutable
class CustomFolder {
  const CustomFolder({
    required this.id,
    required this.accountId,
    required this.remotePath,
    required this.displayName,
    required this.role,
    required this.unreadCount,
    required this.totalCount,
    this.syncedAt,
  });

  final String id;
  final String accountId;
  final String remotePath;
  final String displayName;
  final String role;
  final int unreadCount;
  final int totalCount;
  final String? syncedAt;

  factory CustomFolder.fromJson(Map<String, dynamic> json) => CustomFolder(
        id: json['id'] as String? ?? '',
        accountId: json['account_id'] as String? ?? '',
        remotePath: json['remote_path'] as String? ?? '',
        displayName: json['display_name'] as String? ?? '',
        role: json['role'] as String? ?? 'custom',
        unreadCount: (json['unread_count'] as num?)?.toInt() ?? 0,
        totalCount: (json['total_count'] as num?)?.toInt() ?? 0,
        syncedAt: json['synced_at'] as String?,
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'account_id': accountId,
        'remote_path': remotePath,
        'display_name': displayName,
        'role': role,
        'unread_count': unreadCount,
        'total_count': totalCount,
        if (syncedAt != null) 'synced_at': syncedAt,
      };

  CustomFolder copyWith({
    String? id,
    String? accountId,
    String? remotePath,
    String? displayName,
    String? role,
    int? unreadCount,
    int? totalCount,
    String? syncedAt,
  }) =>
      CustomFolder(
        id: id ?? this.id,
        accountId: accountId ?? this.accountId,
        remotePath: remotePath ?? this.remotePath,
        displayName: displayName ?? this.displayName,
        role: role ?? this.role,
        unreadCount: unreadCount ?? this.unreadCount,
        totalCount: totalCount ?? this.totalCount,
        syncedAt: syncedAt ?? this.syncedAt,
      );
}

@immutable
class UnreadSummary {
  const UnreadSummary({
    required this.totalInbox,
    this.byAccount = const {},
    this.byRole = const {},
    this.totalByRole,
    this.awaitingCount,
    this.followupDueCount,
    this.screenerCount,
  });

  final int totalInbox;
  final Map<String, int> byAccount;
  final Map<String, int> byRole;
  final Map<String, int>? totalByRole;
  final int? awaitingCount;
  final int? followupDueCount;
  final int? screenerCount;

  static Map<String, int> _intMap(dynamic raw) {
    if (raw is! Map) return const {};
    return raw.map(
      (k, v) => MapEntry(k.toString(), (v as num?)?.toInt() ?? 0),
    );
  }

  factory UnreadSummary.fromJson(Map<String, dynamic> json) => UnreadSummary(
        totalInbox: (json['total_inbox'] as num?)?.toInt() ?? 0,
        byAccount: _intMap(json['by_account']),
        byRole: _intMap(json['by_role']),
        totalByRole: json['total_by_role'] is Map
            ? _intMap(json['total_by_role'])
            : null,
        awaitingCount: (json['awaiting_count'] as num?)?.toInt(),
        followupDueCount: (json['followup_due_count'] as num?)?.toInt(),
        screenerCount: (json['screener_count'] as num?)?.toInt(),
      );

  Map<String, dynamic> toJson() => {
        'total_inbox': totalInbox,
        'by_account': byAccount,
        'by_role': byRole,
        if (totalByRole != null) 'total_by_role': totalByRole,
        if (awaitingCount != null) 'awaiting_count': awaitingCount,
        if (followupDueCount != null) 'followup_due_count': followupDueCount,
        if (screenerCount != null) 'screener_count': screenerCount,
      };

  UnreadSummary copyWith({
    int? totalInbox,
    Map<String, int>? byAccount,
    Map<String, int>? byRole,
    Map<String, int>? totalByRole,
    int? awaitingCount,
    int? followupDueCount,
    int? screenerCount,
  }) =>
      UnreadSummary(
        totalInbox: totalInbox ?? this.totalInbox,
        byAccount: byAccount ?? this.byAccount,
        byRole: byRole ?? this.byRole,
        totalByRole: totalByRole ?? this.totalByRole,
        awaitingCount: awaitingCount ?? this.awaitingCount,
        followupDueCount: followupDueCount ?? this.followupDueCount,
        screenerCount: screenerCount ?? this.screenerCount,
      );
}

@immutable
class Draft {
  const Draft({
    required this.id,
    required this.accountId,
    this.fromAlias,
    required this.threadId,
    this.to = const [],
    this.cc = const [],
    this.bcc = const [],
    required this.subject,
    required this.bodyHtml,
    required this.bodyText,
    this.inReplyTo,
    this.references,
    this.attachmentIds = const [],
    this.attachments,
    this.sendStatus,
    this.sendError,
    this.scheduledSendAt,
    this.isAiPredraft,
    required this.updatedAt,
  });

  final String id;
  final String accountId;
  final String? fromAlias;
  final String threadId;
  final List<Address> to;
  final List<Address> cc;
  final List<Address> bcc;
  final String subject;
  final String bodyHtml;
  final String bodyText;
  final String? inReplyTo;
  final List<String>? references;
  final List<String> attachmentIds;
  final List<AttachmentMeta>? attachments;
  final String? sendStatus;
  final String? sendError;
  final String? scheduledSendAt;
  final bool? isAiPredraft;
  final String updatedAt;

  factory Draft.fromJson(Map<String, dynamic> json) => Draft(
        id: json['id'] as String? ?? '',
        accountId: json['account_id'] as String? ?? '',
        fromAlias: json['from_alias'] as String?,
        threadId: json['thread_id'] as String? ?? '',
        to: (json['to'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(Address.fromJson)
                .toList(growable: false) ??
            const [],
        cc: (json['cc'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(Address.fromJson)
                .toList(growable: false) ??
            const [],
        bcc: (json['bcc'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(Address.fromJson)
                .toList(growable: false) ??
            const [],
        subject: json['subject'] as String? ?? '',
        bodyHtml: json['body_html'] as String? ?? '',
        bodyText: json['body_text'] as String? ?? '',
        inReplyTo: json['in_reply_to'] as String?,
        references: (json['references'] as List<dynamic>?)
            ?.map((e) => e.toString())
            .toList(growable: false),
        attachmentIds: (json['attachment_ids'] as List<dynamic>?)
                ?.map((e) => e.toString())
                .toList(growable: false) ??
            const [],
        attachments: (json['attachments'] as List<dynamic>?)
            ?.whereType<Map<String, dynamic>>()
            .map(AttachmentMeta.fromJson)
            .toList(growable: false),
        sendStatus: json['send_status'] as String?,
        sendError: json['send_error'] as String?,
        scheduledSendAt: json['scheduled_send_at'] as String?,
        isAiPredraft: json['is_ai_predraft'] as bool?,
        updatedAt: json['updated_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'account_id': accountId,
        if (fromAlias != null) 'from_alias': fromAlias,
        'thread_id': threadId,
        'to': to.map((e) => e.toJson()).toList(growable: false),
        'cc': cc.map((e) => e.toJson()).toList(growable: false),
        'bcc': bcc.map((e) => e.toJson()).toList(growable: false),
        'subject': subject,
        'body_html': bodyHtml,
        'body_text': bodyText,
        if (inReplyTo != null) 'in_reply_to': inReplyTo,
        if (references != null) 'references': references,
        'attachment_ids': attachmentIds,
        if (attachments != null)
          'attachments':
              attachments!.map((e) => e.toJson()).toList(growable: false),
        if (sendStatus != null) 'send_status': sendStatus,
        if (sendError != null) 'send_error': sendError,
        if (scheduledSendAt != null) 'scheduled_send_at': scheduledSendAt,
        if (isAiPredraft != null) 'is_ai_predraft': isAiPredraft,
        'updated_at': updatedAt,
      };

  Draft copyWith({
    String? id,
    String? accountId,
    String? fromAlias,
    String? threadId,
    List<Address>? to,
    List<Address>? cc,
    List<Address>? bcc,
    String? subject,
    String? bodyHtml,
    String? bodyText,
    String? inReplyTo,
    List<String>? references,
    List<String>? attachmentIds,
    List<AttachmentMeta>? attachments,
    String? sendStatus,
    String? sendError,
    String? scheduledSendAt,
    bool? isAiPredraft,
    String? updatedAt,
  }) =>
      Draft(
        id: id ?? this.id,
        accountId: accountId ?? this.accountId,
        fromAlias: fromAlias ?? this.fromAlias,
        threadId: threadId ?? this.threadId,
        to: to ?? this.to,
        cc: cc ?? this.cc,
        bcc: bcc ?? this.bcc,
        subject: subject ?? this.subject,
        bodyHtml: bodyHtml ?? this.bodyHtml,
        bodyText: bodyText ?? this.bodyText,
        inReplyTo: inReplyTo ?? this.inReplyTo,
        references: references ?? this.references,
        attachmentIds: attachmentIds ?? this.attachmentIds,
        attachments: attachments ?? this.attachments,
        sendStatus: sendStatus ?? this.sendStatus,
        sendError: sendError ?? this.sendError,
        scheduledSendAt: scheduledSendAt ?? this.scheduledSendAt,
        isAiPredraft: isAiPredraft ?? this.isAiPredraft,
        updatedAt: updatedAt ?? this.updatedAt,
      );
}

@immutable
class ScheduledMessage {
  const ScheduledMessage({
    required this.id,
    required this.accountId,
    required this.accountEmail,
    this.to = const [],
    required this.subject,
    required this.snippet,
    required this.sendStatus,
    this.scheduledSendAt,
    this.sendError,
  });

  final String id;
  final String accountId;
  final String accountEmail;
  final List<Address> to;
  final String subject;
  final String snippet;
  final String sendStatus;
  final String? scheduledSendAt;
  final String? sendError;

  factory ScheduledMessage.fromJson(Map<String, dynamic> json) =>
      ScheduledMessage(
        id: json['id'] as String? ?? '',
        accountId: json['account_id'] as String? ?? '',
        accountEmail: json['account_email'] as String? ?? '',
        to: (json['to'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(Address.fromJson)
                .toList(growable: false) ??
            const [],
        subject: json['subject'] as String? ?? '',
        snippet: json['snippet'] as String? ?? '',
        sendStatus: json['send_status'] as String? ?? '',
        scheduledSendAt: json['scheduled_send_at'] as String?,
        sendError: json['send_error'] as String?,
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'account_id': accountId,
        'account_email': accountEmail,
        'to': to.map((e) => e.toJson()).toList(growable: false),
        'subject': subject,
        'snippet': snippet,
        'send_status': sendStatus,
        if (scheduledSendAt != null) 'scheduled_send_at': scheduledSendAt,
        if (sendError != null) 'send_error': sendError,
      };

  ScheduledMessage copyWith({
    String? id,
    String? accountId,
    String? accountEmail,
    List<Address>? to,
    String? subject,
    String? snippet,
    String? sendStatus,
    String? scheduledSendAt,
    String? sendError,
  }) =>
      ScheduledMessage(
        id: id ?? this.id,
        accountId: accountId ?? this.accountId,
        accountEmail: accountEmail ?? this.accountEmail,
        to: to ?? this.to,
        subject: subject ?? this.subject,
        snippet: snippet ?? this.snippet,
        sendStatus: sendStatus ?? this.sendStatus,
        scheduledSendAt: scheduledSendAt ?? this.scheduledSendAt,
        sendError: sendError ?? this.sendError,
      );
}

@immutable
class Note {
  const Note({
    required this.id,
    required this.threadId,
    required this.content,
    required this.color,
    required this.isPinned,
    required this.createdAt,
    required this.updatedAt,
  });

  final String id;
  final String threadId;
  final String content;
  final String color;
  final bool isPinned;
  final String createdAt;
  final String updatedAt;

  factory Note.fromJson(Map<String, dynamic> json) => Note(
        id: json['id'] as String? ?? '',
        threadId: json['thread_id'] as String? ?? '',
        content: json['content'] as String? ?? '',
        color: json['color'] as String? ?? 'yellow',
        isPinned: json['is_pinned'] as bool? ?? false,
        createdAt: json['created_at'] as String? ?? '',
        updatedAt: json['updated_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'thread_id': threadId,
        'content': content,
        'color': color,
        'is_pinned': isPinned,
        'created_at': createdAt,
        'updated_at': updatedAt,
      };

  Note copyWith({
    String? id,
    String? threadId,
    String? content,
    String? color,
    bool? isPinned,
    String? createdAt,
    String? updatedAt,
  }) =>
      Note(
        id: id ?? this.id,
        threadId: threadId ?? this.threadId,
        content: content ?? this.content,
        color: color ?? this.color,
        isPinned: isPinned ?? this.isPinned,
        createdAt: createdAt ?? this.createdAt,
        updatedAt: updatedAt ?? this.updatedAt,
      );
}

@immutable
class Template {
  const Template({
    required this.id,
    required this.name,
    required this.subject,
    required this.bodyHtml,
    required this.createdAt,
    required this.updatedAt,
  });

  final String id;
  final String name;
  final String subject;
  final String bodyHtml;
  final String createdAt;
  final String updatedAt;

  factory Template.fromJson(Map<String, dynamic> json) => Template(
        id: json['id'] as String? ?? '',
        name: json['name'] as String? ?? '',
        subject: json['subject'] as String? ?? '',
        bodyHtml: json['body_html'] as String? ?? '',
        createdAt: json['created_at'] as String? ?? '',
        updatedAt: json['updated_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'name': name,
        'subject': subject,
        'body_html': bodyHtml,
        'created_at': createdAt,
        'updated_at': updatedAt,
      };

  Template copyWith({
    String? id,
    String? name,
    String? subject,
    String? bodyHtml,
    String? createdAt,
    String? updatedAt,
  }) =>
      Template(
        id: id ?? this.id,
        name: name ?? this.name,
        subject: subject ?? this.subject,
        bodyHtml: bodyHtml ?? this.bodyHtml,
        createdAt: createdAt ?? this.createdAt,
        updatedAt: updatedAt ?? this.updatedAt,
      );
}

@immutable
class Contact {
  const Contact({
    required this.id,
    required this.email,
    required this.displayName,
    required this.interactionCount,
    required this.lastContactedAt,
    required this.notes,
    required this.createdAt,
    required this.updatedAt,
  });

  final String id;
  final String email;
  final String displayName;
  final int interactionCount;
  final String lastContactedAt;
  final String notes;
  final String createdAt;
  final String updatedAt;

  factory Contact.fromJson(Map<String, dynamic> json) => Contact(
        id: json['id'] as String? ?? '',
        email: json['email'] as String? ?? '',
        displayName: json['display_name'] as String? ?? '',
        interactionCount: (json['interaction_count'] as num?)?.toInt() ?? 0,
        lastContactedAt: json['last_contacted_at'] as String? ?? '',
        notes: json['notes'] as String? ?? '',
        createdAt: json['created_at'] as String? ?? '',
        updatedAt: json['updated_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'email': email,
        'display_name': displayName,
        'interaction_count': interactionCount,
        'last_contacted_at': lastContactedAt,
        'notes': notes,
        'created_at': createdAt,
        'updated_at': updatedAt,
      };

  Contact copyWith({
    String? id,
    String? email,
    String? displayName,
    int? interactionCount,
    String? lastContactedAt,
    String? notes,
    String? createdAt,
    String? updatedAt,
  }) =>
      Contact(
        id: id ?? this.id,
        email: email ?? this.email,
        displayName: displayName ?? this.displayName,
        interactionCount: interactionCount ?? this.interactionCount,
        lastContactedAt: lastContactedAt ?? this.lastContactedAt,
        notes: notes ?? this.notes,
        createdAt: createdAt ?? this.createdAt,
        updatedAt: updatedAt ?? this.updatedAt,
      );
}

@immutable
class SendEmailInput {
  const SendEmailInput({
    required this.accountId,
    this.fromAlias,
    required this.to,
    this.cc,
    this.bcc,
    required this.subject,
    required this.bodyHtml,
    required this.bodyText,
    this.inReplyTo,
    this.references,
    this.attachmentIds,
    this.draftId,
    this.scheduledAt,
    this.followupAt,
    this.undoSeconds,
  });

  final String accountId;
  final String? fromAlias;
  final List<String> to;
  final List<String>? cc;
  final List<String>? bcc;
  final String subject;
  final String bodyHtml;
  final String bodyText;
  final String? inReplyTo;
  final List<String>? references;
  final List<String>? attachmentIds;
  final String? draftId;
  final String? scheduledAt;
  final String? followupAt;
  final int? undoSeconds;

  Map<String, dynamic> toJson() => {
        'account_id': accountId,
        if (fromAlias != null) 'from_alias': fromAlias,
        'to': to,
        if (cc != null) 'cc': cc,
        if (bcc != null) 'bcc': bcc,
        'subject': subject,
        'body_html': bodyHtml,
        'body_text': bodyText,
        if (inReplyTo != null) 'in_reply_to': inReplyTo,
        if (references != null) 'references': references,
        if (attachmentIds != null) 'attachment_ids': attachmentIds,
        if (draftId != null) 'draft_id': draftId,
        if (scheduledAt != null) 'scheduled_at': scheduledAt,
        if (followupAt != null) 'followup_at': followupAt,
        if (undoSeconds != null) 'undo_seconds': undoSeconds,
      };
}

@immutable
class SendEmailResponse {
  const SendEmailResponse({
    this.ok,
    this.scheduled,
    this.status,
    this.rfcMessageId,
    this.undoToken,
    this.undoExpiresAt,
    this.draftId,
  });

  final bool? ok;
  final bool? scheduled;
  final String? status;
  final String? rfcMessageId;
  final String? undoToken;
  final String? undoExpiresAt;
  final String? draftId;

  factory SendEmailResponse.fromJson(Map<String, dynamic> json) =>
      SendEmailResponse(
        ok: json['ok'] as bool?,
        scheduled: json['scheduled'] as bool?,
        status: json['status'] as String?,
        rfcMessageId: json['rfc_message_id'] as String?,
        undoToken: json['undo_token'] as String?,
        undoExpiresAt: json['undo_expires_at'] as String?,
        draftId: json['draft_id'] as String?,
      );

  Map<String, dynamic> toJson() => {
        if (ok != null) 'ok': ok,
        if (scheduled != null) 'scheduled': scheduled,
        if (status != null) 'status': status,
        if (rfcMessageId != null) 'rfc_message_id': rfcMessageId,
        if (undoToken != null) 'undo_token': undoToken,
        if (undoExpiresAt != null) 'undo_expires_at': undoExpiresAt,
        if (draftId != null) 'draft_id': draftId,
      };

  SendEmailResponse copyWith({
    bool? ok,
    bool? scheduled,
    String? status,
    String? rfcMessageId,
    String? undoToken,
    String? undoExpiresAt,
    String? draftId,
  }) =>
      SendEmailResponse(
        ok: ok ?? this.ok,
        scheduled: scheduled ?? this.scheduled,
        status: status ?? this.status,
        rfcMessageId: rfcMessageId ?? this.rfcMessageId,
        undoToken: undoToken ?? this.undoToken,
        undoExpiresAt: undoExpiresAt ?? this.undoExpiresAt,
        draftId: draftId ?? this.draftId,
      );
}

@immutable
class BackfillResponse {
  const BackfillResponse({
    required this.queued,
    this.fetched,
    this.hasMore,
    this.folderRole,
    this.oldestUid,
  });

  final bool queued;
  final int? fetched;
  final bool? hasMore;
  final String? folderRole;
  final int? oldestUid;

  factory BackfillResponse.fromJson(Map<String, dynamic> json) =>
      BackfillResponse(
        queued: json['queued'] as bool? ?? false,
        fetched: (json['fetched'] as num?)?.toInt(),
        hasMore: json['has_more'] as bool?,
        folderRole: json['folder_role'] as String?,
        oldestUid: (json['oldest_uid'] as num?)?.toInt(),
      );

  Map<String, dynamic> toJson() => {
        'queued': queued,
        if (fetched != null) 'fetched': fetched,
        if (hasMore != null) 'has_more': hasMore,
        if (folderRole != null) 'folder_role': folderRole,
        if (oldestUid != null) 'oldest_uid': oldestUid,
      };

  BackfillResponse copyWith({
    bool? queued,
    int? fetched,
    bool? hasMore,
    String? folderRole,
    int? oldestUid,
  }) =>
      BackfillResponse(
        queued: queued ?? this.queued,
        fetched: fetched ?? this.fetched,
        hasMore: hasMore ?? this.hasMore,
        folderRole: folderRole ?? this.folderRole,
        oldestUid: oldestUid ?? this.oldestUid,
      );
}
