#import <Foundation/Foundation.h>
#import <Security/Security.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ApplicationServices/ApplicationServices.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#include <string.h>
#include <unistd.h>

static NSString * const kMiniKVMKeychainService = @"com.minikvm.autounlock";

static NSMutableDictionary *mk_keychain_base_query(void) {
    NSString *account = NSUserName() ?: @"default";
    return [@{
        (__bridge id)kSecClass: (__bridge id)kSecClassGenericPassword,
        (__bridge id)kSecAttrService: kMiniKVMKeychainService,
        (__bridge id)kSecAttrAccount: account,
    } mutableCopy];
}

int mk_unlock_save_password(const char *pwd) {
    if (pwd == NULL || pwd[0] == '\0') {
        return -1;
    }
    @autoreleasepool {
        NSMutableDictionary *delQuery = mk_keychain_base_query();
        SecItemDelete((__bridge CFDictionaryRef)delQuery);

        NSData *data = [NSData dataWithBytes:pwd length:strlen(pwd)];
        NSMutableDictionary *addQuery = mk_keychain_base_query();
        addQuery[(__bridge id)kSecValueData] = data;
        addQuery[(__bridge id)kSecAttrLabel] = @"MiniKVM Auto Unlock";
        OSStatus st = SecItemAdd((__bridge CFDictionaryRef)addQuery, NULL);
        return (int)st;
    }
}

int mk_unlock_has_password(void) {
    @autoreleasepool {
        NSMutableDictionary *q = mk_keychain_base_query();
        q[(__bridge id)kSecReturnAttributes] = @YES;
        q[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;
        CFTypeRef out = NULL;
        OSStatus st = SecItemCopyMatching((__bridge CFDictionaryRef)q, &out);
        if (out != NULL) {
            CFRelease(out);
        }
        return (st == errSecSuccess) ? 1 : 0;
    }
}

int mk_unlock_clear_password(void) {
    @autoreleasepool {
        NSMutableDictionary *q = mk_keychain_base_query();
        OSStatus st = SecItemDelete((__bridge CFDictionaryRef)q);
        if (st == errSecSuccess || st == errSecItemNotFound) {
            return 0;
        }
        return (int)st;
    }
}

int mk_unlock_is_locked(void) {
    @autoreleasepool {
        CFDictionaryRef dict = CGSessionCopyCurrentDictionary();
        if (dict == NULL) {
            return 0;
        }
        int locked = 0;
        CFBooleanRef val = (CFBooleanRef)CFDictionaryGetValue(dict, CFSTR("CGSSessionScreenIsLocked"));
        if (val != NULL && CFGetTypeID(val) == CFBooleanGetTypeID()) {
            locked = CFBooleanGetValue(val) ? 1 : 0;
        }
        CFRelease(dict);
        return locked;
    }
}

static void mk_unlock_wake_display(void) {
    IOPMAssertionID aid = 0;
    if (IOPMAssertionDeclareUserActivity(CFSTR("MiniKVM AutoUnlock"), kIOPMUserActiveLocal, &aid) == kIOReturnSuccess) {
        usleep(80 * 1000);
        IOPMAssertionRelease(aid);
    }
}

static void mk_post_unicode_char(CGEventSourceRef src, UniChar ch) {
    CGEventRef down = CGEventCreateKeyboardEvent(src, 0, true);
    if (down != NULL) {
        CGEventKeyboardSetUnicodeString(down, 1, &ch);
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
    }
    usleep(6 * 1000);
    CGEventRef up = CGEventCreateKeyboardEvent(src, 0, false);
    if (up != NULL) {
        CGEventKeyboardSetUnicodeString(up, 1, &ch);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(up);
    }
}

static void mk_post_return_key(CGEventSourceRef src) {
    CGEventRef down = CGEventCreateKeyboardEvent(src, (CGKeyCode)0x24, true);
    if (down != NULL) {
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
    }
    usleep(12 * 1000);
    CGEventRef up = CGEventCreateKeyboardEvent(src, (CGKeyCode)0x24, false);
    if (up != NULL) {
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(up);
    }
}

int mk_unlock_perform(void) {
    @autoreleasepool {
        if (!mk_unlock_is_locked()) {
            return 0;
        }
        if (!AXIsProcessTrusted()) {
            return 2;
        }

        // 从钥匙串安全读取本机登录密码。
        NSMutableDictionary *q = mk_keychain_base_query();
        q[(__bridge id)kSecReturnData] = @YES;
        q[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;
        CFTypeRef dataRef = NULL;
        OSStatus st = SecItemCopyMatching((__bridge CFDictionaryRef)q, &dataRef);
        if (st != errSecSuccess || dataRef == NULL) {
            return 1;
        }
        NSData *pwdData = (NSData *)dataRef;
        NSString *pwdStr = [[NSString alloc] initWithData:pwdData encoding:NSUTF8StringEncoding];
        CFRelease(dataRef);
        if (pwdStr == nil || pwdStr.length == 0) {
            [pwdStr release];
            return 1;
        }

        // 唤醒黑屏显示器并等待 loginwindow 密码输入框就绪。
        mk_unlock_wake_display();
        CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        if (src != NULL) {
            CGEventSourceSetLocalEventsSuppressionInterval(src, 0.0);
        }

        // 发一次无害按键唤醒屏保/密码输入框聚焦。
        CGEventRef shiftWake = CGEventCreateKeyboardEvent(src, (CGKeyCode)0x38, false);
        if (shiftWake != NULL) {
            CGEventSetType(shiftWake, kCGEventFlagsChanged);
            CGEventSetFlags(shiftWake, 0);
            CGEventPost(kCGHIDEventTap, shiftWake);
            CFRelease(shiftWake);
        }

        // 等待密码框稳定，期间若用户自己已解锁则立刻退出。
        for (int i = 0; i < 9; i++) {
            usleep(50 * 1000);
            if (!mk_unlock_is_locked()) {
                [pwdStr release];
                if (src != NULL) CFRelease(src);
                return 0;
            }
        }

        NSUInteger len = pwdStr.length;
        UniChar *chars = (UniChar *)calloc(len, sizeof(UniChar));
        if (chars == NULL) {
            [pwdStr release];
            if (src != NULL) CFRelease(src);
            return -1;
        }
        [pwdStr getCharacters:chars range:NSMakeRange(0, len)];
        [pwdStr release];

        for (NSUInteger i = 0; i < len; i++) {
            if (!mk_unlock_is_locked()) {
                break;
            }
            mk_post_unicode_char(src, chars[i]);
            usleep(12 * 1000);
        }
        memset_s(chars, len * sizeof(UniChar), 0, len * sizeof(UniChar));
        free(chars);

        usleep(60 * 1000);
        if (mk_unlock_is_locked()) {
            mk_post_return_key(src);
        }
        if (src != NULL) {
            CFRelease(src);
        }

        // 轮询最多 2.5 秒确认解锁生效。
        for (int i = 0; i < 25; i++) {
            usleep(100 * 1000);
            if (!mk_unlock_is_locked()) {
                return 0;
            }
        }
        return 3;
    }
}
